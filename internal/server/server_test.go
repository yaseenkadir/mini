package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/mcpmini/mini/internal/config"
	"github.com/mcpmini/mini/internal/server"
	"github.com/mcpmini/mini/internal/transport"
)

func newTestServer(t *testing.T) *server.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return server.New(config.DefaultConfig(), logger)
}

func fakeConn(tools ...string) *transport.FakeConnection {
	defs := make([]transport.ToolDefinition, len(tools))
	for i, name := range tools {
		defs[i] = transport.ToolDefinition{
			Name:        name,
			Description: "desc for " + name,
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}
	}
	return &transport.FakeConnection{Tools: defs, Responses: make(map[string]json.RawMessage)}
}

func rpc(method string, params any) []byte {
	p, _ := json.Marshal(params)
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": json.RawMessage(p)}
	b, _ := json.Marshal(req)
	return append(b, '\n')
}

func callTool(name string, args any) []byte {
	a, _ := json.Marshal(args)
	return rpc("tools/call", map[string]any{"name": name, "arguments": json.RawMessage(a)})
}

func parseResponse(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var resp map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data), &resp); err != nil {
		t.Fatalf("parse response: %v\nraw: %s", err, data)
	}
	return resp
}

func serve(t *testing.T, srv *server.Server, input []byte) map[string]any {
	t.Helper()
	ctx := context.Background()

	var callReq struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(input), &callReq); err != nil || len(callReq.ID) == 0 {
		t.Fatalf("serve: could not extract id from input: %s", input)
	}
	wantID := string(callReq.ID)

	initParams, _ := json.Marshal(map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	initReq, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": json.RawMessage(initParams)})
	fullInput := append(append(initReq, '\n'), input...)

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, bytes.NewReader(fullInput), &out) }()
	<-done

	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if string(msg.ID) == wantID {
			return parseResponse(t, line)
		}
	}
	t.Fatalf("no response with id=%s found in output: %s", wantID, out.String())
	return nil
}

func toolResultText(t *testing.T, resp map[string]any) string {
	t.Helper()
	if errVal := resp["error"]; errVal != nil {
		t.Logf("rpc error: %v", errVal)
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result in response: %v", resp)
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("no content in result: %v", result)
	}
	return content[0].(map[string]any)["text"].(string)
}

func TestInitialize(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	in := bytes.NewReader(rpc("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	}))
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, in, &out) }()
	<-done

	resp := parseResponse(t, out.Bytes())
	result := resp["result"].(map[string]any)
	if result["protocolVersion"] != "2025-03-26" {
		t.Errorf("unexpected protocol version: %v", result["protocolVersion"])
	}
}

func TestDiscoverEmpty(t *testing.T) {
	srv := newTestServer(t)
	resp := serve(t, srv, callTool("list", map[string]any{}))

	text := toolResultText(t, resp)
	var results []any
	if err := json.Unmarshal([]byte(text), &results); err != nil {
		t.Fatalf("discover result not JSON array: %v\n%s", err, text)
	}
	if len(results) != 0 {
		t.Errorf("expected empty discover, got %d tools", len(results))
	}
}

func TestDiscoverListsTools(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	sc := config.ServerConfig{Name: "ci"}
	srv.AddConnection(ctx, sc, fakeConn("getBuild", "listPipelines"))

	resp := serve(t, srv, callTool("list", map[string]any{}))
	text := toolResultText(t, resp)

	var results []map[string]any
	json.Unmarshal([]byte(text), &results)

	if len(results) != 2 {
		t.Errorf("expected 2 tools, got %d", len(results))
	}
}

func TestDiscoverSearch(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	sc := config.ServerConfig{Name: "ci"}
	srv.AddConnection(ctx, sc, fakeConn("getBuild", "listPipelines"))

	resp := serve(t, srv, callTool("list", map[string]any{"query": "build"}))
	text := toolResultText(t, resp)

	var results []map[string]any
	json.Unmarshal([]byte(text), &results)

	if len(results) != 1 {
		t.Errorf("expected 1 search result, got %d", len(results))
	}
	if results[0]["name"] != "ci.getBuild" {
		t.Errorf("unexpected result: %v", results[0]["name"])
	}
}

func TestExecuteRoutesToUpstream(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	fake := fakeConn("getBuild")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"build ok"}]}`)
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fake)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "ci",
		"tool":   "getBuild",
		"params": map[string]any{"id": "123"},
	}))

	if resp["error"] != nil {
		t.Fatalf("unexpected error: %v", resp["error"])
	}
}

func TestExecuteRejectsProtectedTools(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	perm := &config.PermissionsConfig{Protected: []string{"deleteProject"}}
	sc := config.ServerConfig{Name: "ci", Permissions: perm}
	srv.AddConnection(ctx, sc, fakeConn("deleteProject"))

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "ci",
		"tool":   "deleteProject",
		"params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	if text == "" {
		t.Fatal("expected error message in content")
	}
	// Should mention exec_protected
	if !bytes.Contains([]byte(text), []byte("exec_protected")) {
		t.Errorf("error should mention exec_protected, got: %s", text)
	}
}

func TestExecuteUnknownServer(t *testing.T) {
	srv := newTestServer(t)
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "nobody",
		"tool":   "doThing",
		"params": map[string]any{},
	}))
	text := toolResultText(t, resp)
	if text == "" {
		t.Fatal("expected error content")
	}
}

func TestActionDispatchMergesDefaultArgs(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	fake := fakeConn("list_pull_requests")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"[]"}]}`)
	srv.AddConnection(ctx, config.ServerConfig{Name: "gh"}, fake)

	srv.RegisterAction(config.ActionConfig{
		Name:        "my_prs",
		Description: "My open PRs",
		Server:      "gh",
		Tool:        "list_pull_requests",
		DefaultArgs: map[string]any{"state": "open", "author": "me"},
	})

	// Call with an override — call-time 'state' should win over default.
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "gh",
		"tool":   "my_prs",
		"params": map[string]any{"state": "closed"},
	}))

	if resp["error"] != nil {
		t.Fatalf("unexpected error: %v", resp["error"])
	}

	// Verify the actual arguments sent upstream include the override and the default.
	var callParams transport.ToolCallParams
	if err := json.Unmarshal(fake.LastParams, &callParams); err != nil {
		t.Fatalf("unmarshal upstream params: %v", err)
	}
	if got := callParams.Arguments["state"]; got != "closed" {
		t.Errorf("expected call-time state=closed to override default, got %v", got)
	}
	if got := callParams.Arguments["author"]; got != "me" {
		t.Errorf("expected default author=me to be preserved, got %v", got)
	}
}

func TestConfigureStatus(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fakeConn("getBuild", "listBuilds"))

	resp := serve(t, srv, callTool("configure", map[string]any{"action": "status"}))
	text := toolResultText(t, resp)

	var status map[string]any
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status not JSON: %v\n%s", err, text)
	}
	if status["servers"] == nil {
		t.Error("expected servers in status")
	}
}
