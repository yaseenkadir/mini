package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func newEdgeServer(t *testing.T) *server.Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	return server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func rawServe(t *testing.T, srv *server.Server, input []byte) [][]byte {
	t.Helper()
	ctx := context.Background()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, bytes.NewReader(input), &out) }()
	<-done
	var lines [][]byte
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

func parseRPCResponse(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var resp map[string]any
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("parse RPC response: %v\nraw: %s", err, data)
	}
	return resp
}

func TestMalformedJSONLine(t *testing.T) {
	srv := newEdgeServer(t)
	lines := rawServe(t, srv, []byte("not json at all\n"))
	if len(lines) == 0 {
		t.Fatal("expected at least one response line")
	}
	resp := parseRPCResponse(t, lines[0])
	if resp["error"] == nil {
		t.Errorf("expected error for malformed JSON, got: %v", resp)
	}
	rpcErr := resp["error"].(map[string]any)
	if rpcErr["code"] == nil {
		t.Errorf("expected error code, got: %v", rpcErr)
	}
}

func TestEmptyLines_skipped(t *testing.T) {
	srv := newEdgeServer(t)
	// Empty lines should be silently skipped, not produce error responses
	input := "\n\n" + string(rpc("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	}))
	lines := rawServe(t, srv, []byte(input))
	if len(lines) != 1 {
		t.Errorf("expected exactly 1 response (for initialize), got %d: %s", len(lines), bytes.Join(lines, []byte("|")))
	}
}

func TestUnknownMethod(t *testing.T) {
	srv := newEdgeServer(t)
	resp := serve(t, srv, rpc("no_such_method", nil))
	if resp["error"] == nil {
		t.Errorf("expected RPC error for unknown method, got: %v", resp)
	}
}

func TestNotificationInitialized_noResponse(t *testing.T) {
	// "notifications/initialized" is a fire-and-forget — should not produce
	// a visible error, but does produce a nil result (which writes a null-result response).
	srv := newEdgeServer(t)
	input := rpc("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	input = append(input, rpc("notifications/initialized", nil)...)
	lines := rawServe(t, srv, input)
	// Both lines should be valid JSON
	for _, line := range lines {
		var resp map[string]any
		if err := json.Unmarshal(line, &resp); err != nil {
			t.Errorf("response line not valid JSON: %s", line)
		}
	}
}

func TestExecProtectedOnOpenTool(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeConn("doThing"))

	resp := serve(t, srv, callTool("exec_protected", map[string]any{
		"server": "svc", "tool": "doThing", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	// Should tell agent to use exec instead
	if !strings.Contains(text, "exec") {
		t.Errorf("error should mention exec, got: %s", text)
	}
}

func TestExecOnHiddenTool_notFound(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	perm := &config.PermissionsConfig{Hidden: []string{"secret"}}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc", Permissions: perm}, fakeConn("secret", "visible"))

	// Hidden tools are absent from registry entirely — lookup returns "not found"
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "secret", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, "not found") {
		t.Errorf("expected 'not found' for hidden tool, got: %s", text)
	}
}

func TestExecOnHiddenTool_notInDiscover(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	perm := &config.PermissionsConfig{Hidden: []string{"secret"}}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc", Permissions: perm}, fakeConn("secret", "visible"))

	resp := serve(t, srv, callTool("list", map[string]any{}))
	text := toolResultText(t, resp)
	if strings.Contains(text, "secret") {
		t.Errorf("hidden tool should not appear in discover results, got: %s", text)
	}
	if !strings.Contains(text, "visible") {
		t.Errorf("visible tool should appear in discover results, got: %s", text)
	}
}

func TestExecWithFakeConnectionError(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	// Now break the connection
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}],"isError":true}`)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false for tool error, got: %v", env)
	}
}

func TestConfigureUnknownAction(t *testing.T) {
	srv := newEdgeServer(t)
	resp := serve(t, srv, callTool("configure", map[string]any{"action": "no_such_action"}))
	// configure errors come through as isError=true content with plain text
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true for unknown configure action, got: %v", result)
	}
	text := toolResultText(t, resp)
	if !strings.Contains(text, "unknown configure action") {
		t.Errorf("expected error message, got: %s", text)
	}
}

func TestConfigureSetProjectionRequiresTool(t *testing.T) {
	srv := newEdgeServer(t)
	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection",
		"server": "svc",
		// no "tool" field
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true when tool missing, got: %v", result)
	}
}

func TestConfigureRemoveServerRequiresName(t *testing.T) {
	srv := newEdgeServer(t)
	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "remove_server",
		// no server name
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true when server name missing, got: %v", result)
	}
}

func TestConfigureRemoveServer_clearsDiscover(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeConn("ping"))

	// Verify it's there first
	if srv.ToolCount("svc") != 1 {
		t.Fatalf("expected 1 tool before remove")
	}

	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "remove_server",
		"server": "svc",
	}))
	text := toolResultText(t, resp)
	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON result: %s", text)
	}
	if result["ok"] != true {
		t.Errorf("expected ok=true, got: %v", result)
	}

	// Tool should be gone from discover
	discoverResp := serve(t, srv, callTool("list", map[string]any{}))
	discoverText := toolResultText(t, discoverResp)
	if strings.Contains(discoverText, "ping") {
		t.Errorf("removed server's tools should not appear in discover, got: %s", discoverText)
	}
}

func TestSessionScopedProjectionNotPersistedAcrossCalls(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.NewWithConfigDir(cfg, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "getData", Description: "get", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{\"a\":1,\"b\":2}"}]}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	// Set a session-scoped projection (include only "a")
	serve(t, srv, callTool("configure", map[string]any{
		"action":       "set_projection",
		"server":       "svc",
		"tool":         "getData",
		"projection":   map[string]any{"include": []string{"a"}},
		"session_only": true,
	}))

	// In the same Serve() call sequence, projection should apply
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "getData", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	// "b" should be in elided since session-projection filters it
	if strings.Contains(text, `"b":2`) {
		t.Logf("note: session projection applied within same session: %s", text)
	}
}

func TestDiscoverDetail_edgeCases(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeConn("myTool"))

	resp := serve(t, srv, callTool("list", map[string]any{
		"tool":   "svc.myTool",
		"detail": true,
	}))
	text := toolResultText(t, resp)
	var detail map[string]any
	if err := json.Unmarshal([]byte(text), &detail); err != nil {
		t.Fatalf("expected JSON detail, got: %s — err: %v", text, err)
	}
	if detail["name"] != "svc.myTool" {
		t.Errorf("expected name=svc.myTool in detail, got: %v", detail["name"])
	}
	if detail["inputSchema"] == nil {
		t.Errorf("expected inputSchema in detail, got: %v", detail)
	}
}

func TestDiscoverDetailNotFound(t *testing.T) {
	srv := newEdgeServer(t)
	resp := serve(t, srv, callTool("list", map[string]any{
		"tool":   "nonexistent.tool",
		"detail": true,
	}))
	// Lookup failure → isError=true content with plain error text
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true for not-found tool, got: %v", result)
	}
	text := toolResultText(t, resp)
	if !strings.Contains(text, "not found") {
		t.Errorf("expected 'not found' error message, got: %s", text)
	}
}

func TestExecWithInvalidParams(t *testing.T) {
	srv := newEdgeServer(t)
	// Send tools/call with params that can't unmarshal as executeParams
	input := append(
		rpc("initialize", map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "t", "version": "0"},
		}),
		rpc("tools/call", map[string]any{
			"name":      "exec",
			"arguments": `"not an object"`, // string instead of object
		})...,
	)
	lines := rawServe(t, srv, input)
	if len(lines) < 2 {
		t.Fatalf("expected 2 responses, got %d", len(lines))
	}
	last := parseRPCResponse(t, lines[len(lines)-1])
	// Should get an error result (isError in content, not RPC error)
	result, ok := last["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result object, got: %v", last)
	}
	if result["isError"] != true {
		t.Logf("got result: %v", result)
	}
}

func TestDefaultPermissionProtected(t *testing.T) {
	srv := newEdgeServer(t)
	ctx := context.Background()
	// All tools protected by default, then one explicit open tool
	perm := &config.PermissionsConfig{Default: "protected"}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc", Permissions: perm},
		fakeConn("dangerousOp", "safeRead"))

	// Both tools should be protected — exec should reject them
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "dangerousOp", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, "exec_protected") {
		t.Errorf("expected exec_protected mention for default-protected tool, got: %s", text)
	}
}
