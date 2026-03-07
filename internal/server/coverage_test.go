package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func TestToolsList_returnsProxySchemas(t *testing.T) {
	srv := newTestServer(t)
	resp := serve(t, srv, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n"))

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result, got: %v", resp)
	}
	tools, ok := result["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("expected non-empty tools list, got: %v", result)
	}
	if len(tools) < 4 {
		t.Errorf("expected at least 4 proxy tools, got %d", len(tools))
	}
}

func TestConfigureReload_emptyDir(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.NewWithConfigDir(cfg, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))

	resp := serve(t, srv, callTool("configure", map[string]any{"action": "reload"}))
	text := toolResultText(t, resp)

	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON from reload, got: %s", text)
	}
	if result["ok"] != true {
		t.Errorf("expected ok=true from reload, got: %v", result)
	}
}

func TestConfigureReload_loadsProjectionsFromDisk(t *testing.T) {
	dir := t.TempDir()
	projDir := filepath.Join(dir, "projections")
	os.MkdirAll(projDir, 0700)
	projYAML := `search:
  string_limit: 50
`
	os.WriteFile(filepath.Join(projDir, "myserver.yaml"), []byte(projYAML), 0600)

	serversYAML := `servers:
  - name: myserver
    command: echo
    projections:
      search:
        string_limit: 50
`
	os.WriteFile(filepath.Join(dir, "servers.yaml"), []byte(serversYAML), 0600)

	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.NewWithConfigDir(cfg, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))

	resp := serve(t, srv, callTool("configure", map[string]any{"action": "reload"}))
	text := toolResultText(t, resp)

	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON from reload, got: %s", text)
	}
	if result["ok"] != true {
		t.Errorf("expected ok=true from reload, got: %v", result)
	}
}

func TestConfigureAddServer_noConfig(t *testing.T) {
	srv := newTestServer(t)
	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "add_server",
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true when config omitted, got: %v", result)
	}
}

func TestConfigureAddServer_viaHTTP(t *testing.T) {
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		id := req["id"]
		switch method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "fake", "version": "0"},
				},
			})
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "ping", "description": "ping", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		default:
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id, "result": nil,
			})
		}
	}))
	defer mcp.Close()

	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	cfg.DangerousAllowPrivateURLs = true // httptest.NewServer uses 127.0.0.1
	srv := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":      "dynamic",
			"transport": "http",
			"url":       mcp.URL,
		},
	}))
	text := toolResultText(t, resp)

	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON from add_server, got: %s", text)
	}
	if result["ok"] != true {
		t.Errorf("expected ok=true from add_server, got: %v", result)
	}
	if result["server"] != "dynamic" {
		t.Errorf("expected server=dynamic, got: %v", result["server"])
	}

	listResp := serve(t, srv, callTool("list", map[string]any{}))
	listText := toolResultText(t, listResp)
	var tools []any
	json.Unmarshal([]byte(listText), &tools)
	if len(tools) != 1 {
		t.Errorf("expected 1 tool after add_server, got %d: %s", len(tools), listText)
	}
}

func TestExecuteProtected_callsProtectedTool(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "deleteAll", Description: "delete everything", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"deleted"}]}`),
		},
	}
	perm := &config.PermissionsConfig{Protected: []string{"deleteAll"}}
	srv.AddConnection(ctx, config.ServerConfig{Name: "db", Permissions: perm}, fake)

	resp := serve(t, srv, callTool("exec_protected", map[string]any{
		"server": "db",
		"tool":   "deleteAll",
		"params": map[string]any{},
	}))
	if resp["error"] != nil {
		t.Fatalf("unexpected RPC error: %v", resp["error"])
	}
	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope: %s", text)
	}
	if env["ok"] != true {
		t.Errorf("expected ok=true for valid protected call, got: %v", env)
	}
}

func TestBuildEnvelope_linesFormat(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()

	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "list", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"[{\"id\":1,\"name\":\"foo\"},{\"id\":2,\"name\":\"bar\"}]"}]}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	serve(t, srv, callTool("configure", map[string]any{
		"action":       "set_projection",
		"server":       "svc",
		"tool":         "list",
		"session_only": true,
		"projection":   map[string]any{"format": "lines"},
	}))

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "list", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	if len(text) == 0 {
		t.Error("expected non-empty lines output")
	}
}
