package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func okRPCResponse(id any) []byte {
	return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"ok":true}}`, id))
}

func newHungServer(t *testing.T) *httptest.Server {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-done:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	return srv
}

func TestHTTPConnection_versionHeaderSent(t *testing.T) {
	var receivedVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedVersion = r.Header.Get("X-Minimcp-Version")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": map[string]any{},
		})
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, false)
	conn.Call(t.Context(), "ping", nil) //nolint:errcheck

	if receivedVersion != Version {
		t.Errorf("expected X-Minimcp-Version: %s, got %q", Version, receivedVersion)
	}
}

func TestHTTPConnection_versionHeaderDisabled(t *testing.T) {
	var receivedVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedVersion = r.Header.Get("X-Minimcp-Version")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": map[string]any{},
		})
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, true /* noVersionHeader */)
	conn.Call(t.Context(), "ping", nil) //nolint:errcheck

	if receivedVersion != "" {
		t.Errorf("expected no X-Minimcp-Version header, got %q", receivedVersion)
	}
}

func TestHTTPConnection_customHeadersSent(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": map[string]any{},
		})
	}))
	defer srv.Close()

	headers := map[string]string{"Authorization": "Bearer mytoken"}
	conn, _ := NewHTTPConnection(srv.URL, headers, true)
	conn.Call(t.Context(), "ping", nil) //nolint:errcheck

	if gotAuth != "Bearer mytoken" {
		t.Errorf("expected Authorization header, got %q", gotAuth)
	}
}

func TestHTTPConnection_sessionIDPersisted(t *testing.T) {
	callCount := 0
	var receivedSessionID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Mcp-Session-Id", "sess-abc")
		} else {
			receivedSessionID = r.Header.Get("Mcp-Session-Id")
		}
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": callCount, "result": map[string]any{},
		})
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, true)
	conn.Call(t.Context(), "first", nil)  //nolint:errcheck
	conn.Call(t.Context(), "second", nil) //nolint:errcheck

	if receivedSessionID != "sess-abc" {
		t.Errorf("expected session ID sess-abc on second call, got %q", receivedSessionID)
	}
}

func TestHTTPConnection_4xxError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not authorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, true)
	_, err := conn.Call(t.Context(), "ping", nil)
	if err == nil {
		t.Fatal("expected error for 401 response")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error should mention 401, got: %v", err)
	}
}

func TestHTTPConnection_5xxError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, true)
	_, err := conn.Call(t.Context(), "ping", nil)
	if err == nil {
		t.Fatal("expected error for 500 response")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error should mention 500, got: %v", err)
	}
}

func TestHTTPConnection_redirectBlocked(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect was followed — session token could be exfiltrated")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
	}))
	defer target.Close()

	redirecter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirecter.Close()

	conn, _ := NewHTTPConnection(redirecter.URL, nil, true)
	_, err := conn.Call(t.Context(), "ping", nil)
	_ = err
}

func TestHTTPClientTimeout_firesForHungServer(t *testing.T) {
	srv := newHungServer(t)

	conn, _ := NewHTTPConnection(srv.URL, nil, true, 100*time.Millisecond)
	start := time.Now()
	_, err := conn.Call(t.Context(), "ping", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error for hung server")
	}
	if elapsed > 5*time.Second {
		t.Errorf("client timeout took too long: %v", elapsed)
	}
}

func TestHTTPClientTimeout_defaultAllowsLongRunning(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Write(okRPCResponse(1))
	}))
	defer slow.Close()

	conn, _ := NewHTTPConnection(slow.URL, nil, true)
	_, err := conn.Call(t.Context(), "ping", nil)
	if err != nil {
		t.Fatalf("unexpected error for slow-but-valid server: %v", err)
	}
}

func TestHTTPClientTimeout_contextFiresBeforeClientTimeout(t *testing.T) {
	srv := newHungServer(t)

	conn, _ := NewHTTPConnection(srv.URL, nil, true, 10*time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := conn.Call(ctx, "ping", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected context deadline error")
	}
	if elapsed > 5*time.Second {
		t.Errorf("context timeout took too long: %v", elapsed)
	}
}

func TestListTools_successfulHandshakeAndList(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		calls++
		switch req["method"] {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req["id"],
				"result": map[string]any{"protocolVersion": ProtocolVersion},
			})
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req["id"],
				"result": map[string]any{
					"tools": []any{
						map[string]any{"name": "do_thing", "description": "does a thing", "inputSchema": map[string]any{}},
					},
				},
			})
		}
	}))
	defer srv.Close()

	conn, err := NewHTTPConnection(srv.URL, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	tools, err := conn.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 {
		t.Errorf("expected 1 tool, got %d", len(tools))
	}
	if tools[0].Name != "do_thing" {
		t.Errorf("unexpected tool name: %s", tools[0].Name)
	}
	if calls != 3 {
		t.Errorf("expected 3 calls (initialize + notifications/initialized + tools/list), got %d", calls)
	}
}

func TestListTools_propagatesInputSchema(t *testing.T) {
	schema := `{"type":"object","properties":{"path":{"type":"string"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		switch req["method"] {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{}})
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req["id"],
				"result": map[string]any{
					"tools": []any{
						map[string]any{"name": "read_file", "inputSchema": json.RawMessage(schema)},
					},
				},
			})
		}
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, false)
	defer conn.Close()

	tools, err := conn.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if string(tools[0].InputSchema) != schema {
		t.Errorf("schema mismatch: got %s", tools[0].InputSchema)
	}
}

func TestHealth_returns200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, false)
	defer conn.Close()

	if err := conn.Health(context.Background()); err != nil {
		t.Errorf("expected healthy, got: %v", err)
	}
}

func TestHealth_returns500_isError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	conn, _ := NewHTTPConnection(srv.URL, nil, false)
	defer conn.Close()

	if err := conn.Health(context.Background()); err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestClose_isNoop(t *testing.T) {
	conn, _ := NewHTTPConnection("http://localhost:1", nil, false)
	if err := conn.Close(); err != nil {
		t.Errorf("Close() returned unexpected error: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Errorf("second Close() returned error: %v", err)
	}
}
