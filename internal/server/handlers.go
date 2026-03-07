package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
	"github.com/minimcp/minimcp/internal/response"
)


// discoverParams are the optional params for the discover tool.
type discoverParams struct {
	Query  string `json:"query"`
	Tool   string `json:"tool"`
	Detail bool   `json:"detail"`
}

// executeParams are the params for the execute and execute_protected tools.
type executeParams struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Params map[string]any `json:"params"`
}

func (s *Server) handleDiscover(ctx context.Context, raw json.RawMessage) (any, error) {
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

func toolFullName(server, tool string) string { return server + "." + tool }

func (s *Server) handleExecute(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p executeParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	fullName := toolFullName(p.Server, p.Tool)
	entry, err := s.reg.Lookup(fullName)
	if err != nil {
		return nil, err
	}

	if entry.Permission == config.PermProtected {
		return nil, fmt.Errorf("tool %q requires approval — use execute_protected instead", fullName)
	}

	return s.callUpstream(ctx, p, session)
}

func (s *Server) handleExecuteProtected(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p executeParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	fullName := toolFullName(p.Server, p.Tool)
	entry, err := s.reg.Lookup(fullName)
	if err != nil {
		return nil, err
	}
	if entry.Permission != config.PermProtected {
		return nil, fmt.Errorf("tool %q is not protected — use execute instead", fullName)
	}

	if err := s.approval.RequestApproval(ctx, p.Server, p.Tool, p.Params); err != nil {
		return nil, fmt.Errorf("approval denied: %w", err)
	}

	return s.callUpstream(ctx, p, session)
}

func (s *Server) callUpstream(ctx context.Context, p executeParams, session *Session) (any, error) {
	upstream, err := s.getUpstream(p.Server)
	if err != nil {
		return nil, err
	}

	ctx, cancel := applyToolTimeout(ctx, upstream.cfg.ToolTimeout)
	defer cancel()
	raw, toolErr := upstream.callTool(ctx, p.Tool, p.Params)
	if toolErr != nil {
		if isConnError(toolErr) && upstream.reconnecting.CompareAndSwap(false, true) {
			go s.reconnectLoop(upstream)
		}
		return response.BuildError("tool_error", toolErr.Error(), false, ""), nil
	}

	return s.buildEnvelope(p.Server, p.Tool, raw, session)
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

// renderLines renders the envelope as a compact line-per-item format.
// For responses with a primary array, each item is one line.
// This is ~40% more compact than JSON for list data.
func renderLines(server, tool string, e *response.Envelope) string {
	var b strings.Builder

	header := "[" + server + "." + tool + "]"
	if e.File != nil {
		header += " file:" + *e.File
	}
	b.WriteString(header + "\n")

	if !e.OK {
		fmt.Fprintf(&b, "ERROR %s: %s\n", e.Error, e.Message)
		return b.String()
	}

	// Top-level array — render each item directly
	if arr, ok := e.Data.([]any); ok {
		writeItems(&b, arr)
		return b.String()
	}

	if s, ok := e.Data.(string); ok {
		b.WriteString(s)
		b.WriteByte('\n')
		return b.String()
	}

	m, ok := e.Data.(map[string]any)
	if !ok {
		raw, _ := json.Marshal(e.Data)
		b.Write(raw)
		b.WriteByte('\n')
		return b.String()
	}

	// Find the largest top-level array — that's the primary list; print scalars alongside
	var mainKey string
	var mainArr []any
	for k, v := range m {
		if arr, ok := v.([]any); ok && len(arr) > len(mainArr) {
			mainKey, mainArr = k, arr
		}
	}
	for k, v := range m {
		if k == mainKey {
			continue
		}
		switch v.(type) {
		case map[string]any, []any:
			// skip complex nested values
		default:
			fmt.Fprintf(&b, "%s:%v\n", k, v)
		}
	}

	writeItems(&b, mainArr)
	return b.String()
}

// writeItems renders a slice of items. If all items are objects with identical
// keys, it emits a single header row then value-only rows (TOON-style), saving
// ~30-50% tokens vs repeating key:value on every line.
func writeItems(b *strings.Builder, items []any) {
	if headers := uniformKeys(items); headers != nil {
		b.WriteString(strings.Join(headers, " ") + "\n")
		for _, item := range items {
			b.WriteString(renderValueRow(item.(map[string]any), headers) + "\n")
		}
		return
	}
	for _, item := range items {
		switch v := item.(type) {
		case string:
			b.WriteString(v + "\n")
		case map[string]any:
			b.WriteString(renderItemLine(v) + "\n")
		}
	}
}

// uniformKeys returns sorted keys if every item is a map with identical keys,
// nil otherwise. Requires at least 2 items to be worth a header row.
func uniformKeys(items []any) []string {
	if len(items) < 2 {
		return nil
	}
	first, ok := items[0].(map[string]any)
	if !ok {
		return nil
	}
	keys := sortedKeys(first)
	for _, item := range items[1:] {
		m, ok := item.(map[string]any)
		if !ok || len(m) != len(keys) {
			return nil
		}
		for _, k := range keys {
			if _, exists := m[k]; !exists {
				return nil
			}
		}
	}
	return keys
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// renderValueRow emits column values in header order; uses "-" for zero/null/false.
func renderValueRow(m map[string]any, headers []string) string {
	parts := make([]string, len(headers))
	for i, k := range headers {
		parts[i] = formatScalar(m[k])
	}
	return strings.Join(parts, " ")
}

func formatScalar(v any) string {
	switch sv := v.(type) {
	case nil:
		return "-"
	case bool:
		if sv {
			return "true"
		}
		return "-"
	case float64:
		if sv == 0 {
			return "-"
		}
		return fmt.Sprintf("%v", sv)
	case int:
		if sv == 0 {
			return "-"
		}
		return fmt.Sprintf("%d", sv)
	case int64:
		if sv == 0 {
			return "-"
		}
		return fmt.Sprintf("%d", sv)
	case string:
		if sv == "" {
			return "-"
		}
		sv = strings.ReplaceAll(sv, "\n", " ")
		sv = strings.ReplaceAll(sv, "\r", "")
		if len(sv) > 80 {
			sv = sv[:77] + "..."
		}
		return sv
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// renderItemLine renders a map as space-separated key:value pairs,
// skipping zero/empty/false values (they add noise without information).
func renderItemLine(m map[string]any) string {
	nums := make([]string, 0, len(m))
	strs := make([]string, 0, len(m))
	arrs := make([]string, 0, 2)
	for k, v := range m {
		switch sv := v.(type) {
		case float64:
			if sv != 0 {
				nums = append(nums, fmt.Sprintf("%s:%v", k, sv))
			}
		case int:
			if sv != 0 {
				nums = append(nums, fmt.Sprintf("%s:%d", k, sv))
			}
		case int64:
			if sv != 0 {
				nums = append(nums, fmt.Sprintf("%s:%d", k, sv))
			}
		case bool:
			if sv {
				nums = append(nums, "+"+k)
			}
		case string:
			if sv != "" {
				sv = strings.ReplaceAll(sv, "\n", " ")
				sv = strings.ReplaceAll(sv, "\r", "")
				if len(sv) > 80 {
					sv = sv[:77] + "..."
				}
				strs = append(strs, fmt.Sprintf("%s:%s", k, sv))
			}
		case []any:
			parts := make([]string, 0, len(sv))
			for _, elem := range sv {
				if s, ok := elem.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				arrs = append(arrs, fmt.Sprintf("%s:[%s]", k, strings.Join(parts, ",")))
			}
		}
	}
	all := append(append(nums, strs...), arrs...)
	return strings.Join(all, " ")
}

func (s *Server) resolveProjection(server, tool string, session *Session) *config.ProjectionConfig {
	if p := session.GetProjection(toolFullName(server, tool)); p != nil {
		return p
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if toolMap := s.projections[server]; toolMap != nil {
		return toolMap[tool]
	}
	return nil
}

func (s *Server) persistProjections(serverName string) error {
	s.mu.RLock()
	toolMap := s.projections[serverName]
	s.mu.RUnlock()

	dir := filepath.Join(s.configDir, "projections")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, serverName+".yaml")
	b, err := yaml.Marshal(toolMap)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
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

type configureParams struct {
	Action      string                   `json:"action"`
	ServerName  string                   `json:"server"`
	Tool        string                   `json:"tool"`
	Projection  *config.ProjectionConfig `json:"projection"`
	ServerCfg   *config.ServerConfig     `json:"config"`
	SessionOnly bool                     `json:"session_only"`
}

func (s *Server) handleConfigure(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p configureParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	switch p.Action {
	case "status":
		return s.statusReport(), nil
	case "set_projection":
		return s.setProjection(session, p)
	case "reload":
		return s.reloadProjections()
	case "add_server":
		return s.addServerRuntime(ctx, p)
	case "remove_server":
		return s.removeServerRuntime(p.ServerName)
	default:
		return nil, fmt.Errorf("unknown configure action: %s", p.Action)
	}
}

func (s *Server) setProjection(session *Session, p configureParams) (any, error) {
	if p.Tool == "" {
		return nil, fmt.Errorf("tool is required for set_projection")
	}

	// Session-scoped: temporary, lost when session ends.
	if p.SessionOnly {
		fullName := toolFullName(p.ServerName, p.Tool)
		session.SetProjection(fullName, p.Projection)
		return map[string]any{"ok": true, "scope": "session", "tool": fullName}, nil
	}

	// Server-scoped: live + persisted to disk.
	s.mu.Lock()
	if s.projections[p.ServerName] == nil {
		s.projections[p.ServerName] = make(map[string]*config.ProjectionConfig)
	}
	s.projections[p.ServerName][p.Tool] = p.Projection
	s.mu.Unlock()

	if err := s.persistProjections(p.ServerName); err != nil {
		s.logger.Error("failed to persist projections", "server", p.ServerName, "err", err)
	}

	return map[string]any{"ok": true, "scope": "server", "tool": toolFullName(p.ServerName, p.Tool)}, nil
}

func (s *Server) reloadProjections() (any, error) {
	projections, err := loadServerProjections(s.configDir)
	if err != nil {
		return nil, fmt.Errorf("reload projections: %w", err)
	}
	s.mu.Lock()
	s.projections = projections
	s.mu.Unlock()
	counts := make(map[string]int, len(projections))
	for srv, tools := range projections {
		counts[srv] = len(tools)
	}
	return map[string]any{"ok": true, "loaded": counts}, nil
}

func (s *Server) addServerRuntime(ctx context.Context, p configureParams) (any, error) {
	if p.ServerCfg == nil {
		return nil, fmt.Errorf("config is required for add_server")
	}
	if err := s.AddUpstream(ctx, *p.ServerCfg); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "server": p.ServerCfg.Name}, nil
}

func (s *Server) removeServerRuntime(serverName string) (any, error) {
	if serverName == "" {
		return nil, fmt.Errorf("server is required for remove_server")
	}
	s.mu.Lock()
	u, ok := s.upstreams[serverName]
	if ok {
		delete(s.upstreams, serverName)
	}
	s.mu.Unlock()
	if ok {
		u.shutdown()
		u.mu.Lock()
		u.conn.Close()
		u.mu.Unlock()
	}

	s.reg.RemoveServer(serverName)
	return map[string]any{"ok": true, "server": serverName}, nil
}

func (s *Server) statusReport() map[string]any {
	s.mu.RLock()
	upstreamsCopy := make(map[string]*upstreamServer, len(s.upstreams))
	for name, u := range s.upstreams {
		upstreamsCopy[name] = u
	}
	projInfo := make(map[string][]string)
	for srv, tools := range s.projections {
		names := make([]string, 0, len(tools))
		for t := range tools {
			names = append(names, t)
		}
		projInfo[srv] = names
	}
	s.mu.RUnlock()

	servers := make(map[string]any, len(upstreamsCopy))
	for name, u := range upstreamsCopy {
		info := u.stats()
		info["tools"] = s.reg.ToolCount(name) // outside s.mu — reg has its own lock
		servers[name] = info
	}

	fileCount, usedBytes := s.store.Stats()
	return map[string]any{
		"servers": servers,
		"store": map[string]any{
			"files":   fileCount,
			"used_mb": float64(usedBytes) / (1024 * 1024),
		},
		"projections": projInfo,
	}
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
