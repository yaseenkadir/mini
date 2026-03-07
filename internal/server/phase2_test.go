package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/minimcp/minimcp/internal/approval"
	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func newApprovedServer(t *testing.T) *server.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(config.DefaultConfig(), logger)
	srv.SetApprovalHandler(approval.AutoApprove{})
	return srv
}

func newDeniedServer(t *testing.T) *server.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(config.DefaultConfig(), logger)
	srv.SetApprovalHandler(approval.AutoDeny{})
	return srv
}

func TestExecuteProtectedWithApproval(t *testing.T) {
	srv := newApprovedServer(t)
	ctx := context.Background()
	perm := &config.PermissionsConfig{Protected: []string{"sendMessage"}}
	fake := fakeConn("sendMessage")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"sent"}]}`)
	srv.AddConnection(ctx, config.ServerConfig{Name: "slack", Permissions: perm}, fake)

	resp := serve(t, srv, callTool("execute_protected", map[string]any{
		"server": "slack",
		"tool":   "sendMessage",
		"params": map[string]any{"text": "hello"},
	}))

	if resp["error"] != nil {
		t.Fatalf("unexpected rpc error: %v", resp["error"])
	}
}

func TestExecuteProtectedDenied(t *testing.T) {
	srv := newDeniedServer(t)
	ctx := context.Background()
	perm := &config.PermissionsConfig{Protected: []string{"sendMessage"}}
	srv.AddConnection(ctx, config.ServerConfig{Name: "slack", Permissions: perm}, fakeConn("sendMessage"))

	resp := serve(t, srv, callTool("execute_protected", map[string]any{
		"server": "slack",
		"tool":   "sendMessage",
		"params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	if !bytes.Contains([]byte(text), []byte("denied")) {
		t.Errorf("expected denial message, got: %s", text)
	}
}

func TestConfigureSetProjection(t *testing.T) {
	srv := newTestServer(t)

	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection",
		"server": "ci",
		"tool":   "getBuild",
		"projection": map[string]any{
			"include": []string{"status", "branch"},
		},
	}))

	text := toolResultText(t, resp)
	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if result["ok"] != true {
		t.Errorf("expected ok:true, got %v", result)
	}
}

func TestConfigureRemoveServer(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fakeConn("getBuild"))

	serve(t, srv, callTool("configure", map[string]any{
		"action": "remove_server",
		"server": "ci",
	}))

	// After removal, discover should return 0 tools
	resp2 := serve(t, srv, callTool("discover", map[string]any{}))
	text := toolResultText(t, resp2)
	var results []any
	json.Unmarshal([]byte(text), &results)
	if len(results) != 0 {
		t.Errorf("expected 0 tools after remove, got %d", len(results))
	}
}

func TestDiscoverDetail(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "getBuild", Description: "Get a build by ID", InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)},
		},
		Responses: make(map[string]json.RawMessage),
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, conn)

	resp := serve(t, srv, callTool("discover", map[string]any{
		"tool":   "ci.getBuild",
		"detail": true,
	}))

	text := toolResultText(t, resp)
	var detail map[string]any
	if err := json.Unmarshal([]byte(text), &detail); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	if detail["name"] != "ci.getBuild" {
		t.Errorf("unexpected name: %v", detail["name"])
	}
	if detail["inputSchema"] == nil {
		t.Error("expected inputSchema in detail response")
	}
}
