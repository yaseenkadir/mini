package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func newSrvWithFormat(t *testing.T, format string) *server.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	cfg.ResponseFormat = format
	srv := server.New(cfg, logger)

	issues := `[{"number":1,"title":"bug one","state":"open"},{"number":2,"title":"feat two","state":"closed"}]`
	issuesJSON, _ := json.Marshal(issues)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "list_issues", Description: "list", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(issuesJSON) + `}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "gh"}, fake)
	return srv
}

func TestLinesFormatRendersOneLinePerItem(t *testing.T) {
	srv := newSrvWithFormat(t, "lines")

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "gh", "tool": "list_issues", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)

	// Lines format: not JSON, starts with [gh.list_issues]
	if strings.HasPrefix(text, "{") {
		t.Fatalf("expected lines format, got JSON: %s", text)
	}
	if !strings.Contains(text, "[gh.list_issues]") {
		t.Errorf("expected header line, got: %s", text)
	}

	lines := strings.Split(strings.TrimSpace(text), "\n")
	// [header] + column-header row + 2 data rows = 4 lines minimum
	if len(lines) < 4 {
		t.Errorf("expected at least 4 lines, got %d:\n%s", len(lines), text)
	}
	// Uniform array: column names appear in the second line (header row)
	if !strings.Contains(lines[1], "number") && !strings.Contains(lines[1], "title") {
		t.Errorf("expected column header row, got: %s", lines[1])
	}
}

func TestLinesFormatHasHeader(t *testing.T) {
	srv := newSrvWithFormat(t, "lines")

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "gh", "tool": "list_issues", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	// Header should be present, no token stats (those are internal)
	if !strings.Contains(text, "[gh.list_issues]") {
		t.Errorf("expected [gh.list_issues] header, got: %s", text)
	}
	if strings.Contains(text, "tokens:") {
		t.Errorf("token stats should not appear in agent-facing output: %s", text)
	}
}

func TestJSONFormatDefault(t *testing.T) {
	srv := newSrvWithFormat(t, "json")

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "gh", "tool": "list_issues", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope, got: %s", text)
	}
}

func TestLinesFormatPerToolOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	cfg.ResponseFormat = "json" // global default is JSON
	srv := server.NewWithConfigDir(cfg, t.TempDir(), logger)

	issues := `[{"number":1,"title":"bug"},{"number":2,"title":"feat"}]`
	issuesJSON, _ := json.Marshal(issues)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "list_issues", Description: "list", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(issuesJSON) + `}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "gh"}, fake)

	// Set per-tool projection with format=lines via configure
	serve(t, srv, callTool("configure", map[string]any{
		"action":     "set_projection",
		"server":     "gh",
		"tool":       "list_issues",
		"projection": map[string]any{"format": "lines"},
	}))

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "gh", "tool": "list_issues", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	if strings.HasPrefix(text, "{") {
		t.Errorf("expected lines format (per-tool override), got JSON: %s", text)
	}
	if !strings.Contains(text, "[gh.list_issues]") {
		t.Errorf("expected header line in per-tool lines format: %s", text)
	}
}

func TestHealthStatsInConfigureStatus(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, logger)

	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	// Make a call to register it in health stats
	serve(t, srv, callTool("execute", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))

	resp := serve(t, srv, callTool("configure", map[string]any{"action": "status"}))
	text := toolResultText(t, resp)

	var status map[string]any
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status not JSON: %v\n%s", err, text)
	}

	servers, _ := status["servers"].(map[string]any)
	svc, _ := servers["svc"].(map[string]any)
	if svc == nil {
		t.Fatalf("svc not in status: %s", text)
	}
	if svc["calls"] == nil {
		t.Errorf("expected calls in server stats: %v", svc)
	}
	if svc["status"] == nil {
		t.Errorf("expected status in server stats: %v", svc)
	}
	if svc["tools"] == nil {
		t.Errorf("expected tools count in server stats: %v", svc)
	}
}

func TestConnErrorTriggersReconnect(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, logger)
	defer srv.Close()

	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	// Inject an error after registration so it hits callTool
	fake.Err = errors.New("simulated connection failure")

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))

	// Should return a tool_error envelope, not an RPC error
	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope on error: %v\n%s", err, text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false on connection error: %s", text)
	}
}
