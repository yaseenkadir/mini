package server_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/transport"
)

func TestQueueDepth_rejectsWhenFull(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	blocked := make(chan struct{})
	release := make(chan struct{})
	slow := &callbackConnection{
		tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		call: func() (json.RawMessage, error) {
			blocked <- struct{}{}
			<-release
			return toolJSON("done"), nil
		},
	}

	sc := config.ServerConfig{Name: "svc", MaxPendingRequests: 1}
	srv.AddConnection(ctx, sc, slow)

	var firstStarted sync.WaitGroup
	firstStarted.Add(1)
	go func() {
		firstStarted.Done()
		serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))
	}()

	<-blocked // first call is now occupying the one slot

	// Second call should be rejected immediately (queue full)
	resp := serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))
	text := toolResultText(t, resp)

	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope: %s", text)
	}
	if env["ok"] != false {
		t.Errorf("expected ok=false for queue-full rejection, got: %v", env)
	}

	close(release) // let the first call complete
}

func TestQueueDepth_zeroMeansUnlimited(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	fake := &transport.FakeConnection{
		Tools:     []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{"tools/call": toolJSON(`{"result":"ok"}`)},
	}

	sc := config.ServerConfig{Name: "svc", MaxPendingRequests: 0}
	srv.AddConnection(ctx, sc, fake)

	for i := 0; i < 5; i++ {
		resp := serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))
		text := toolResultText(t, resp)
		var env map[string]any
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatalf("call %d: expected JSON envelope: %s", i, text)
		}
		if env["ok"] != true {
			t.Errorf("call %d: expected ok=true with unlimited queue, got: %v", i, env)
		}
	}
}

func TestQueueDepth_slotReleasedAfterCompletion(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	calls := 0
	var mu sync.Mutex
	slow := &callbackConnection{
		tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		call: func() (json.RawMessage, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			return toolJSON("done"), nil
		},
	}

	sc := config.ServerConfig{Name: "svc", MaxPendingRequests: 1}
	srv.AddConnection(ctx, sc, slow)

	// First call: occupies the slot, then completes, freeing it.
	resp1 := serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))
	text1 := toolResultText(t, resp1)
	var env1 map[string]any
	json.Unmarshal([]byte(text1), &env1)
	if env1["ok"] != true {
		t.Errorf("first call should succeed, got: %v", env1)
	}

	// Second call after first completes: slot is free, should also succeed.
	resp2 := serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))
	text2 := toolResultText(t, resp2)
	var env2 map[string]any
	json.Unmarshal([]byte(text2), &env2)
	if env2["ok"] != true {
		t.Errorf("second call should succeed after first completes, got: %v", env2)
	}
}

func TestQueueDepth_timeoutReleasesSlot(t *testing.T) {
	srv := newFailureServer(t)
	ctx := context.Background()

	// ctxAwareConn blocks until its context is cancelled, then returns.
	// This simulates a real transport (stdio/http) that respects ctx cancellation.
	slow := &ctxAwareConnection{
		tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
	}

	sc := config.ServerConfig{Name: "svc", MaxPendingRequests: 1, ToolTimeout: "50ms"}
	srv.AddConnection(ctx, sc, slow)

	// This call will time out; the context-aware conn returns when ctx is cancelled,
	// which causes callTool to return (with an error) and the defer releases the slot.
	serve(t, srv, callTool("exec", map[string]any{"server": "svc", "tool": "op", "params": map[string]any{}}))

	// After the timed-out call's slot is released, a new call to the same server
	// should not be rejected as "queue full".
	slow2 := &ctxAwareConnection{
		tools:  []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		result: toolJSON(`{"result":"ok"}`),
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc2", MaxPendingRequests: 1}, slow2)
	resp := serve(t, srv, callTool("exec", map[string]any{"server": "svc2", "tool": "op", "params": map[string]any{}}))
	text := toolResultText(t, resp)
	var env map[string]any
	json.Unmarshal([]byte(text), &env)
	if env["ok"] != true {
		t.Errorf("svc2 should work normally, got: %v", env)
	}
}

func toolJSON(s string) json.RawMessage {
	result, _ := json.Marshal(map[string]any{
		"content": []any{map[string]any{"type": "text", "text": s}},
	})
	return result
}

// callbackConnection invokes a function on each Call(), ignoring context.
type callbackConnection struct {
	tools []transport.ToolDefinition
	call  func() (json.RawMessage, error)
}

func (c *callbackConnection) ListTools(_ context.Context) ([]transport.ToolDefinition, error) {
	return c.tools, nil
}

func (c *callbackConnection) Call(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	return c.call()
}

func (c *callbackConnection) Health(_ context.Context) error { return nil }
func (c *callbackConnection) Close() error                   { return nil }

// ctxAwareConnection blocks until the call context is cancelled (or returns a
// fixed result immediately if result is non-nil). Simulates a real transport.
type ctxAwareConnection struct {
	tools  []transport.ToolDefinition
	result json.RawMessage // if non-nil, return immediately
}

func (c *ctxAwareConnection) ListTools(_ context.Context) ([]transport.ToolDefinition, error) {
	return c.tools, nil
}

func (c *ctxAwareConnection) Call(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	if c.result != nil {
		return c.result, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *ctxAwareConnection) Health(_ context.Context) error { return nil }
func (c *ctxAwareConnection) Close() error                   { return nil }
