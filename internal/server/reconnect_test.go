package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcpmini/mini/internal/config"
	"github.com/mcpmini/mini/internal/server"
	"github.com/mcpmini/mini/internal/transport"
)

type errAfterRegisterConn struct {
	tools []transport.ToolDefinition
	errFn func() error
}

func (c *errAfterRegisterConn) Call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if err := c.errFn(); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`), nil
}
func (c *errAfterRegisterConn) ListTools(_ context.Context) ([]transport.ToolDefinition, error) {
	return c.tools, nil
}
func (c *errAfterRegisterConn) Health(_ context.Context) error { return nil }
func (c *errAfterRegisterConn) Close() error                   { return nil }

func TestReconnect_changedToolSet_noStaleEntries(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()

	fakeV1 := fakeConn("toolA", "toolB")
	fakeV1.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeV1)

	serve(t, srv, callTool("configure", map[string]any{
		"action": "remove_server",
		"server": "svc",
	}))

	fakeV2 := fakeConn("toolA")
	fakeV2.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeV2)

	t.Run("toolA succeeds after reconnect", func(t *testing.T) {
		resp := serve(t, srv, callTool("exec", map[string]any{
			"server": "svc", "tool": "toolA", "params": map[string]any{},
		}))
		if resp["error"] != nil {
			t.Errorf("unexpected error for toolA: %v", resp["error"])
		}
	})

	t.Run("toolB not found after reconnect with fewer tools", func(t *testing.T) {
		resp := serve(t, srv, callTool("exec", map[string]any{
			"server": "svc", "tool": "toolB", "params": map[string]any{},
		}))
		text := toolResultText(t, resp)
		if text == "" {
			t.Error("expected an error message for missing toolB")
		}
	})
}

func TestReconnect_successAfterFailure(t *testing.T) {
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		id := req["id"]
		method, _ := req["method"].(string)
		switch method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "s", "version": "0"},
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
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": nil})
		}
	}))
	defer httpSrv.Close()

	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

	var errOnCall bool
	errConn := &errAfterRegisterConn{
		tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		errFn: func() error {
			if errOnCall {
				return fmt.Errorf("broken pipe: %w", errors.New("connection reset"))
			}
			return nil
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       httpSrv.URL,
	}, errConn)

	errOnCall = true
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false for conn error, got: %v", env)
	}

	// Allow reconnect to succeed and verify the next call goes through.
	errOnCall = false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp2 := serve(t, srv, callTool("exec", map[string]any{
			"server": "svc", "tool": "ping", "params": map[string]any{},
		}))
		var env2 map[string]any
		if err := json.Unmarshal([]byte(toolResultText(t, resp2)), &env2); err == nil {
			if env2["ok"] == true {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("timed out waiting for successful call after reconnect")
}
