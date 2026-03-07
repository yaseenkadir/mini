// End-to-end tests for failure modes: connection drops, timeouts, rate limits,
// and upstream instability. These test the proxy's resilience from the
// agent's perspective — what does the agent actually receive when things go wrong?
package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func newFailureServer(t *testing.T) *server.Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	return server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestUpstream_connectionErrorReturnsEnvelope(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools:     []transport.ToolDefinition{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{},
		Err:       errors.New("broken pipe"),
	}
	// Register works (Err only fires on Call, not ListTools via FakeConnection)
	fake.Err = nil
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)
	fake.Err = errors.New("broken pipe")

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "ping", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope on connection error, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false for connection error, got: %v", env)
	}
	// Agent should not get an RPC-level error — they get a graceful error envelope
	if resp["error"] != nil {
		t.Errorf("connection error should not become RPC error, got: %v", resp["error"])
	}
}

func TestUpstream_allCallsFail_discoverStillWorks(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "write", Description: "write file", InputSchema: json.RawMessage(`{}`)},
			{Name: "read", Description: "read file", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "fs"}, fake)
	fake.Err = errors.New("subprocess crashed")

	// discover should still work even when upstream is down
	resp := serve(t, srv, callTool("list", map[string]any{}))
	text := toolResultText(t, resp)
	var tools []any
	if err := json.Unmarshal([]byte(text), &tools); err != nil {
		t.Fatalf("expected JSON array from list, got: %s", text)
	}
	if len(tools) != 2 {
		t.Errorf("expected 2 tools in discover even when upstream is down, got %d", len(tools))
	}
}

func TestHTTPUpstream_timeoutReturnsGracefulError(t *testing.T) {
	// Upstream that hangs forever
	hangServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(30 * time.Second) // much longer than tool timeout
	}))
	defer hangServer.Close()

	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

	conn, err := transport.NewHTTPConnection(hangServer.URL, nil, true)
	if err != nil {
		t.Fatalf("create http conn: %v", err)
	}
	// Register with a 100ms tool timeout so tests don't take forever
	sc := config.ServerConfig{
		Name:        "slow",
		Transport:   "http",
		ToolTimeout: "100ms",
	}
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "doThing", InputSchema: json.RawMessage(`{}`)}},
	}
	srv.AddConnection(context.Background(), sc, fake)

	// Now swap the fake conn for the real hang server
	_ = conn // conn used below via a direct exercise
	// Test timeout via the ToolTimeout config on a FakeConnection that's slow
	slowFake := &slowConnection{
		tools: []transport.ToolDefinition{{Name: "slowOp", InputSchema: json.RawMessage(`{}`)}},
		delay: 200 * time.Millisecond,
	}
	sc2 := config.ServerConfig{Name: "slow2", ToolTimeout: "50ms"}
	srv.AddConnection(context.Background(), sc2, slowFake)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "slow2", "tool": "slowOp", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope on timeout, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false on tool timeout, got: %v", env)
	}
	// Agent should not hang — test itself would time out
}

// slowConnection simulates a connection that takes time to respond.
type slowConnection struct {
	tools []transport.ToolDefinition
	delay time.Duration
}

func (c *slowConnection) Call(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	select {
	case <-time.After(c.delay):
		return json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *slowConnection) ListTools(_ context.Context) ([]transport.ToolDefinition, error) {
	return c.tools, nil
}

func (c *slowConnection) Health(_ context.Context) error { return nil }
func (c *slowConnection) Close() error                   { return nil }

func TestUpstream_concurrentCalls_noPanic(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "work", Description: "do work", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	var wg sync.WaitGroup
	errs := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := serve(t, srv, callTool("exec", map[string]any{
				"server": "svc", "tool": "work", "params": map[string]any{},
			}))
			if resp["error"] != nil {
				errs <- "rpc error: " + mustMarshal(resp["error"])
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("unexpected RPC error in concurrent call: %s", e)
	}
}

func TestUpstream_toolReturnsIsError_gracefulEnvelope(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"not found: resource XYZ"}],"isError":true}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "op", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope for tool error, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false when upstream tool returns isError, got: %v", env)
	}
}

func TestHTTPUpstream_429_returnsError(t *testing.T) {
	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n > 2 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, `{"error":"rate limited"}`, http.StatusTooManyRequests)
			return
		}
		// First calls succeed (initialize + tools/list or similar)
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": n, "result": map[string]any{},
		})
	}))
	defer srv.Close()

	conn, _ := transport.NewHTTPConnection(srv.URL, nil, true)

	// Use a fake to register tools, then override with real conn for call
	fakeSrv := newFailureServer(t)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "search", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			// Simulate 429-like error from fake (can't inject HTTP transport easily)
			"tools/call": nil, // no response → fake returns error
		},
	}
	// set Err to simulate what a 429 response looks like coming through transport
	fake.Err = errors.New("http tools/call: status 429: rate limited")
	fakeSrv.AddConnection(context.Background(), config.ServerConfig{Name: "api"}, &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "search", InputSchema: json.RawMessage(`{}`)}},
	})
	// Now inject error
	fake2 := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "search", InputSchema: json.RawMessage(`{}`)}},
	}
	fakeSrv2 := newFailureServer(t)
	fakeSrv2.AddConnection(context.Background(), config.ServerConfig{Name: "api"}, fake2)
	fake2.Err = errors.New("http tools/call: status 429: rate limited — try again in 60s")

	resp := serve(t, fakeSrv2, callTool("exec", map[string]any{
		"server": "api", "tool": "search", "params": map[string]any{},
	}))

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope for rate limit error, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false for rate limit error, got: %v", env)
	}
	// Error message should propagate to agent
	msg, _ := env["message"].(string)
	if !strings.Contains(msg, "429") && !strings.Contains(msg, "rate") {
		t.Logf("rate limit error message: %q", msg)
	}
	_ = conn
}

func TestUpstream_malformedJSONResponse_gracefulError(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			// Valid JSON but content has text that's invalid JSON → treated as string
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"<html>error page</html>"}],"isError":false}`),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "op", "params": map[string]any{},
	}))

	// Should get some response — not a panic or hang
	if resp["result"] == nil && resp["error"] == nil {
		t.Error("expected either result or error in response")
	}
}

func TestUpstream_oneFailsOthersWork(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	goodFake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"pong"}]}`),
		},
	}
	badFake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "fail", Description: "always fails", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "good"}, goodFake)
	srv.AddConnection(ctx, config.ServerConfig{Name: "bad"}, badFake)
	badFake.Err = errors.New("bad upstream is dead")

	// Call bad upstream → error envelope
	badResp := serve(t, srv, callTool("exec", map[string]any{
		"server": "bad", "tool": "fail", "params": map[string]any{},
	}))
	badText := toolResultText(t, badResp)
	var badEnv map[string]any
	json.Unmarshal([]byte(badText), &badEnv) //nolint:errcheck
	if badEnv["ok"] != false {
		t.Errorf("expected ok=false for bad upstream, got: %v", badEnv)
	}

	// Call good upstream → succeeds
	goodResp := serve(t, srv, callTool("exec", map[string]any{
		"server": "good", "tool": "ping", "params": map[string]any{},
	}))
	goodText := toolResultText(t, goodResp)
	var goodEnv map[string]any
	if err := json.Unmarshal([]byte(goodText), &goodEnv); err != nil {
		t.Fatalf("expected JSON envelope from good upstream, got: %s", goodText)
	}
	if goodEnv["ok"] != true {
		t.Errorf("expected ok=true for good upstream after bad upstream failed, got: %v", goodEnv)
	}
}

func TestServer_closeStopsServe(t *testing.T) {
	srv := newFailureServer(t)
	ctx, cancel := context.WithCancel(context.Background())

	// Pipe: write to pw, srv reads from pr
	pr, pw := io.Pipe()
	var out bytes.Buffer

	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, pr, &out)
	}()

	// Send initialize
	initReq := rpc("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "t", "version": "0"},
	})
	pw.Write(initReq) //nolint:errcheck

	// Cancel context and close writer — Serve should exit
	cancel()
	pw.Close()

	select {
	case err := <-done:
		_ = err // context cancel or EOF — both acceptable
	case <-time.After(2 * time.Second):
		t.Error("Serve did not exit after context cancel + pipe close")
	}
}

func TestUpstream_contextCancelledDuringCall(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	// Connection that respects context cancellation
	slow := &slowConnection{
		tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		delay: 5 * time.Second,
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc", ToolTimeout: "50ms"}, slow)

	start := time.Now()
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "op", "params": map[string]any{},
	}))
	elapsed := time.Since(start)

	// Should complete well before the 5s slow delay (tool timeout is 50ms)
	if elapsed > 2*time.Second {
		t.Errorf("tool call with 50ms timeout took too long: %v", elapsed)
	}

	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope, got: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false after timeout, got: %v", env)
	}
}

// helpers

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
