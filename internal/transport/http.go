package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// HTTPConnection implements Connection for streamable HTTP / SSE MCP servers.
// The GitHub MCP and similar servers use this transport: each call is a POST,
// responses may be SSE-wrapped, and a session ID is tracked across calls.
type HTTPConnection struct {
	url       string
	headers   map[string]string
	client    *http.Client
	nextID    atomic.Int64
	sessionID string
	mu        sync.Mutex
}

func NewHTTPConnection(url string, headers map[string]string) (*HTTPConnection, error) {
	return &HTTPConnection{
		url:     url,
		headers: headers,
		client:  &http.Client{},
	}, nil
}

func (c *HTTPConnection) Call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	req := Request{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	return c.post(ctx, req)
}

func (c *HTTPConnection) post(ctx context.Context, rpcReq Request) (json.RawMessage, error) {
	body, err := json.Marshal(rpcReq)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.headers {
		httpReq.Header.Set(k, v)
	}

	c.mu.Lock()
	if c.sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.mu.Unlock()

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http %s: %w", rpcReq.Method, err)
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("http %s: status %d: %s", rpcReq.Method, resp.StatusCode, body)
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	return parseHTTPBody(respBody)
}

// parseHTTPBody handles both plain JSON and SSE-wrapped JSON responses.
// SSE format: "event: message\ndata: {...json...}\n\n"
func parseHTTPBody(body []byte) (json.RawMessage, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, nil
	}

	jsonBytes := body
	if bytes.HasPrefix(body, []byte("event:")) || bytes.HasPrefix(body, []byte("data:")) {
		jsonBytes = extractSSEData(body)
	}

	var rpc Response
	if err := json.Unmarshal(jsonBytes, &rpc); err != nil {
		return nil, fmt.Errorf("parse response: %w: %s", err, jsonBytes[:min(200, len(jsonBytes))])
	}
	if rpc.Error != nil {
		return nil, rpc.Error
	}
	return rpc.Result, nil
}

// extractSSEData pulls the JSON payload out of SSE event lines.
func extractSSEData(body []byte) []byte {
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			return []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return body
}

func (c *HTTPConnection) ListTools(ctx context.Context) ([]ToolDefinition, error) {
	if err := c.initHandshake(ctx); err != nil {
		return nil, err
	}
	raw, err := c.Call(ctx, "tools/list", nil)
	if err != nil {
		return nil, err
	}
	var r ToolsListResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("parse tools/list: %w", err)
	}
	return toToolDefs(r.Tools), nil
}

func (c *HTTPConnection) initHandshake(ctx context.Context) error {
	params, _ := json.Marshal(InitializeParams{
		ProtocolVersion: ProtocolVersion,
		Capabilities:    map[string]any{},
		ClientInfo:      ClientInfo{Name: "minimcp", Version: "0.1.0"},
	})
	_, err := c.Call(ctx, "initialize", params)
	return err
}

func (c *HTTPConnection) Health(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("server error: %d", resp.StatusCode)
	}
	return nil
}

func (c *HTTPConnection) Close() error { return nil }

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
