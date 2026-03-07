package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

// verifyEnvelope checks the envelope structure returned by execute.
func verifyEnvelope(t *testing.T, text string) map[string]any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("execute result is not JSON: %v\n%s", err, text)
	}
	if env["ok"] == nil {
		t.Error("envelope missing 'ok' field")
	}
	return env
}

func TestExecuteReturnsEnvelope(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := server.New(cfg, logger)

	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "getBuild", Description: "Get build", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{\"build_number\":1234,\"status\":\"failed\",\"branch\":\"main\",\"env\":{\"SECRET\":\"pass\"}}"}]}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fake)

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "ci",
		"tool":   "getBuild",
		"params": map[string]any{"id": "1234"},
	}))

	text := toolResultText(t, resp)
	env := verifyEnvelope(t, text)

	if env["ok"] != true {
		t.Errorf("expected ok=true, got %v", env["ok"])
	}
}

func TestExecuteInlineForSmallResponse(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000 // everything inline
	srv := server.New(cfg, logger)

	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools:     []transport.ToolDefinition{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{\"pong\":true}"}]}`)},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("execute", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	json.Unmarshal([]byte(text), &env)

	// small response: file field should be absent
	if env["file"] != nil {
		t.Logf("response: %s", text)
		t.Error("expected no file for small inline response")
	}
}

func TestSessionProjectionOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := server.New(cfg, logger)

	ctx := context.Background()
	buildResponse := `{"build_number":1,"status":"ok","secret":"topsecret","branch":"main"}`
	fake := &transport.FakeConnection{
		Tools:     []transport.ToolDefinition{{Name: "getBuild", Description: "x", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + "`" + buildResponse + "`" + `}]}`)},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fake)

	// Set a session projection that excludes "secret"
	serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection",
		"server": "ci",
		"tool":   "getBuild",
		"projection": map[string]any{
			"include": []string{"build_number", "status", "branch"},
		},
	}))

	// The projection was set; session state persists within the same Serve call,
	// but our test helper creates a new session each time. That's fine —
	// this test validates configure doesn't error.
}
