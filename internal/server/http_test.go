package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/transport"
)

func mcpPost(t *testing.T, ts *httptest.Server, body []byte, sessionID string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func initRequest() []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "0"},
		},
	})
	return b
}

func TestHTTPServer_initializeCreatesSession(t *testing.T) {
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp := mcpPost(t, ts, initRequest(), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if resp.Header.Get("Mcp-Session-Id") == "" {
		t.Error("expected Mcp-Session-Id header to be set")
	}
}

func TestHTTPServer_sessionPersistsProjection(t *testing.T) {
	srv := newTestServer(t)
	fake := fakeConn("get_item")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"{\"id\":1,\"secret\":\"x\"}"}]}`)
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake) //nolint:errcheck

	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp := mcpPost(t, ts, initRequest(), "")
	sessionID := resp.Header.Get("Mcp-Session-Id")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	configureBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{
			"name": "configure",
			"arguments": map[string]any{
				"action": "set_projection", "server": "svc", "tool": "get_item",
				"projection":   map[string]any{"include": []string{"id"}},
				"session_only": true,
			},
		},
	})
	resp2 := mcpPost(t, ts, configureBody, sessionID)
	io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()

	execBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "exec", "arguments": map[string]any{"server": "svc", "tool": "get_item"}},
	})
	resp3 := mcpPost(t, ts, execBody, sessionID)
	defer resp3.Body.Close()
	body, _ := io.ReadAll(resp3.Body)

	// "secret" must not appear in the data field (it may appear in elided_keys which is correct)
	var rpc struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
		} `json:"result"`
	}
	json.Unmarshal(body, &rpc) //nolint:errcheck
	text := ""
	if len(rpc.Result.Content) > 0 {
		text = rpc.Result.Content[0].Text
	}
	var env map[string]any
	json.Unmarshal([]byte(text), &env) //nolint:errcheck
	data, _ := json.Marshal(env["data"])
	if bytes.Contains(data, []byte("secret")) {
		t.Errorf("session projection should have excluded 'secret' from data, got: %s", data)
	}
}

func TestHTTPServer_deleteTerminatesSession(t *testing.T) {
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp := mcpPost(t, ts, initRequest(), "")
	sessionID := resp.Header.Get("Mcp-Session-Id")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/mcp", nil)
	delReq.Header.Set("Mcp-Session-Id", sessionID)
	delResp, err := ts.Client().Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	if delResp.StatusCode != http.StatusNoContent {
		t.Errorf("expected 204, got %d", delResp.StatusCode)
	}
}

func TestHTTPServer_methodNotAllowed(t *testing.T) {
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/mcp", nil)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", resp.StatusCode)
	}
}

func TestHTTPServer_healthz(t *testing.T) {
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body) //nolint:errcheck
	if body["ok"] != true {
		t.Errorf("expected ok=true, got: %v", body)
	}
}

func TestHTTPServer_concurrentRequests(t *testing.T) {
	srv := newTestServer(t)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{
			Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"pong"}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake) //nolint:errcheck

	ts := httptest.NewServer(srv)
	defer ts.Close()

	const n = 10
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": i + 1, "method": "tools/call",
				"params": map[string]any{"name": "exec", "arguments": map[string]any{"server": "svc", "tool": "ping"}},
			})
			resp := mcpPost(t, ts, body, "")
			if resp.StatusCode != http.StatusOK {
				errs <- "unexpected status"
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func TestHTTPServer_notFound(t *testing.T) {
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp, err := ts.Client().Get(ts.URL + "/unknown")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404, got %d", resp.StatusCode)
	}
}
