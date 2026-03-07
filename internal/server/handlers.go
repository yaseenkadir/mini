package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
	"github.com/minimcp/minimcp/internal/registry"
	"github.com/minimcp/minimcp/internal/response"
)

type discoverParams struct {
	Query  string `json:"query"`
	Tool   string `json:"tool"`
	Detail bool   `json:"detail"`
}

type executeParams struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Params map[string]any `json:"params"`
}

func toolFullName(server, tool string) string { return server + "." + tool }

func (s *Server) handleDiscover(_ context.Context, raw json.RawMessage) (any, error) {
	var p discoverParams
	if err := unmarshalOptional(raw, &p); err != nil {
		return nil, err
	}
	switch {
	case p.Tool != "" && p.Detail:
		return s.discoverDetail(p.Tool)
	case p.Query != "":
		return s.reg.Search(p.Query), nil
	default:
		return s.reg.All(), nil
	}
}

func (s *Server) discoverDetail(fullName string) (any, error) {
	e, err := s.reg.Lookup(fullName)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"name":        e.FullName,
		"description": e.Description,
		"server":      e.Server,
		"permission":  e.Permission,
		"inputSchema": e.InputSchema,
	}, nil
}

func (s *Server) handleExecute(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p executeParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	entry, err := s.reg.Lookup(toolFullName(p.Server, p.Tool))
	if err != nil {
		return nil, err
	}
	if entry.Permission == config.PermProtected {
		return nil, fmt.Errorf("tool %q is protected — use exec_protected instead", entry.FullName)
	}
	return s.callUpstream(ctx, p, entry, session)
}

func (s *Server) handleExecuteProtected(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p executeParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	entry, err := s.reg.Lookup(toolFullName(p.Server, p.Tool))
	if err != nil {
		return nil, err
	}
	if entry.Permission != config.PermProtected {
		return nil, fmt.Errorf("tool %q is not protected — use exec instead", entry.FullName)
	}
	return s.callUpstream(ctx, p, entry, session)
}

func (s *Server) callUpstream(ctx context.Context, p executeParams, entry *registry.ToolEntry, session *Session) (any, error) {
	server, tool, params := p.Server, p.Tool, p.Params
	if entry.TargetTool != "" {
		server = entry.TargetServer
		tool = entry.TargetTool
		params = mergeArgs(entry.DefaultArgs, p.Params)
	}

	upstream, err := s.getUpstream(server)
	if err != nil {
		return nil, err
	}

	ctx, cancel := applyToolTimeout(ctx, upstream.cfg.ToolTimeout)
	defer cancel()
	raw, toolErr := upstream.callTool(ctx, tool, params)
	if toolErr != nil {
		if isConnError(toolErr) && upstream.reconnecting.CompareAndSwap(false, true) {
			go s.reconnectLoop(upstream)
		}
		return response.BuildError("tool_error", toolErr.Error(), false, ""), nil
	}
	return s.buildEnvelope(server, tool, raw, session)
}

func mergeArgs(defaults, overrides map[string]any) map[string]any {
	out := make(map[string]any, len(defaults)+len(overrides))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func (s *Server) buildEnvelope(server, tool string, raw json.RawMessage, session *Session) (any, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("parse upstream response: %w", err)
	}

	projCfg := s.resolveProjection(server, tool, session)
	result := projection.Apply(value, projCfg, s.projDefaults)

	env, _, err := s.envelope.Build(server, tool, raw, result.Summary, result.ElidedKeys, result.Passthrough)
	if err != nil {
		return nil, err
	}

	format := s.cfg.ResponseFormat
	if projCfg != nil && projCfg.Format != "" {
		format = projCfg.Format
	}
	if format == "lines" {
		return renderLines(server, tool, env), nil
	}
	return env, nil
}

func (s *Server) resolveProjection(server, tool string, session *Session) *config.ProjectionConfig {
	if p := session.GetProjection(toolFullName(server, tool)); p != nil {
		return p
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	toolMap := s.projections[server]
	if toolMap == nil {
		return nil
	}
	if p := toolMap[tool]; p != nil {
		return p
	}
	return toolMap["*"]
}

func (s *Server) getUpstream(serverName string) (*upstreamServer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.upstreams[serverName]
	if !ok {
		return nil, fmt.Errorf("server not connected: %s", serverName)
	}
	return u, nil
}

func unmarshalOptional(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	s := strings.TrimSpace(string(raw))
	if s == "null" || s == "" {
		return nil
	}
	return json.Unmarshal(raw, v)
}
