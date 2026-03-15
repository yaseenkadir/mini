package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
	"github.com/minimcp/minimcp/internal/registry"
	"github.com/minimcp/minimcp/internal/response"
	"github.com/minimcp/minimcp/internal/transport"
)

type listParams struct {
	Query  string `json:"query"`
	Tool   string `json:"tool"`
	Detail bool   `json:"detail"`
	Hidden bool   `json:"hidden"`
}

type executeParams struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Params map[string]any `json:"params"`
}

func toolFullName(server, tool string) string { return server + "." + tool }

func validateExecuteParams(p executeParams) error {
	if !config.ValidServerName.MatchString(p.Server) {
		return fmt.Errorf("invalid server name: %q", p.Server)
	}
	if !config.ValidToolName.MatchString(p.Tool) {
		return fmt.Errorf("invalid tool name: %q", p.Tool)
	}
	return nil
}

func (s *Server) handleList(_ context.Context, raw json.RawMessage) (any, error) {
	var p listParams
	if err := unmarshalOptional(raw, &p); err != nil {
		return nil, err
	}
	switch {
	case p.Tool != "" && p.Detail:
		return s.listDetail(p.Tool)
	case p.Hidden:
		if s.cfg.DisableListHidden {
			return nil, fmt.Errorf("listing hidden tools is disabled by server configuration (disable_list_hidden: true)")
		}
		return s.reg.AllWithHidden(), nil
	case p.Query != "":
		return s.reg.Search(p.Query), nil
	default:
		return s.reg.All(), nil
	}
}

func (s *Server) listDetail(fullName string) (any, error) {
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
	if err := validateExecuteParams(p); err != nil {
		return nil, err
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
	if err := validateExecuteParams(p); err != nil {
		return nil, err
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
	server, tool, params := resolveTarget(p, entry)
	upstream, err := s.getUpstream(server)
	if err != nil {
		return nil, err
	}
	raw, latencyMs, toolErr := s.dispatchRaw(ctx, upstream, tool, params, session)
	upstream.totalLatencyMs.Add(latencyMs)
	if toolErr != nil {
		session.recordCall(latencyMs, 0, true)
		return response.BuildError("tool_error", toolErr.Error(), false, ""), nil
	}
	result, err := s.buildEnvelope(server, tool, raw, session, latencyMs)
	if err != nil {
		return nil, err
	}
	if env, ok := result.(*response.Envelope); ok {
		upstream.estTokensSaved.Add(int64(env.EstimatedTokensSaved))
	}
	return result, nil
}

func resolveTarget(p executeParams, entry *registry.ToolEntry) (server, tool string, params map[string]any) {
	if entry.TargetTool != "" {
		return entry.TargetServer, entry.TargetTool, mergeArgs(entry.DefaultArgs, p.Params)
	}
	return p.Server, p.Tool, p.Params
}

func (s *Server) dispatchRaw(ctx context.Context, upstream *upstreamServer, tool string, params map[string]any, session *Session) (json.RawMessage, int64, error) {
	ctx, cancel := applyToolTimeout(ctx, upstream.cfg.ToolTimeout)
	defer cancel()
	start := time.Now()
	var raw json.RawMessage
	var err error
	if upstream.cfg.SessionMode == config.SessionModePerSession {
		raw, err = s.callPerSession(ctx, upstream, tool, params, session)
	} else {
		raw, err = upstream.callTool(ctx, tool, params)
		if err != nil && isConnError(err) && upstream.reconnecting.CompareAndSwap(false, true) {
			go s.reconnectLoop(upstream)
		}
	}
	return raw, time.Since(start).Milliseconds(), err
}

func (s *Server) callPerSession(ctx context.Context, upstream *upstreamServer, tool string, params map[string]any, session *Session) (json.RawMessage, error) {
	conn, err := s.getOrDialSessionConn(ctx, upstream, session)
	if err != nil {
		return nil, fmt.Errorf("per_session dial: %w", err)
	}
	args, _ := json.Marshal(transport.ToolCallParams{Name: tool, Arguments: params})
	raw, err := conn.Call(ctx, "tools/call", args)
	if err != nil {
		return nil, connError{err}
	}
	result, toolErr := extractContent(raw)
	return result, toolErr
}

func (s *Server) getOrDialSessionConn(ctx context.Context, upstream *upstreamServer, session *Session) (transport.Connection, error) {
	if conn := session.GetConn(upstream.cfg.Name); conn != nil {
		return conn, nil
	}
	conn, err := dialUpstream(ctx, s.logger, s.cfg, upstream.cfg)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ListTools(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("init per_session conn: %w", err)
	}
	// GetOrSetConn handles the race where two goroutines both dial: the loser's
	// connection is closed and the winner's stored connection is returned.
	return session.GetOrSetConn(upstream.cfg.Name, conn), nil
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

func (s *Server) buildEnvelope(server, tool string, raw json.RawMessage, session *Session, latencyMs int64) (any, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("parse upstream response: %w", err)
	}

	projCfg := s.resolveProjection(server, tool, session)
	result := projection.Apply(value, projCfg, s.projDefaults)

	env, _, err := s.envelope.Build(response.BuildParams{
		Server:      server,
		Tool:        tool,
		Raw:         raw,
		Summary:     result.Summary,
		Elided:      result.ElidedKeys,
		Passthrough: result.Passthrough,
	})
	if err != nil {
		return nil, err
	}
	env.LatencyMs = latencyMs
	session.recordCall(latencyMs, int64(env.EstimatedTokensSaved), false)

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
