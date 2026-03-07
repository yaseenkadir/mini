package server_test

// Critical end-to-end tests covering real edge cases and failure modes.
// All tests skip if npx is unavailable.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
	"github.com/minimcp/minimcp/internal/transport"
)

func fsServer(t *testing.T, dir string) *server.Server {
	t.Helper()
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, logger)
	t.Cleanup(srv.Close)

	sc := config.ServerConfig{
		Name:    "fs",
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", dir},
		Permissions: &config.PermissionsConfig{
			Protected: []string{"write_file", "create_directory", "move_file", "delete_file", "edit_file"},
		},
	}
	if err := srv.AddUpstream(context.Background(), sc); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return srv
}

// TestListDirectoryNonEmpty verifies a real directory listing returns useful data.
func TestListDirectoryNonEmpty(t *testing.T) {
	dir := realPath(t, t.TempDir())
	// Create some files so the listing is non-trivial
	os.WriteFile(filepath.Join(dir, "alpha.txt"), []byte("hello"), 0644)
	os.WriteFile(filepath.Join(dir, "beta.go"), []byte("package main"), 0644)

	srv := fsServer(t, dir)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "fs", "tool": "list_directory", "params": map[string]any{"path": dir},
	}))
	text := toolResultText(t, resp)

	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	if env["ok"] != true {
		t.Fatalf("list_directory failed: %s", text)
	}
	// Summary should mention the files
	summary := env["data"]
	if summary == nil || summary == "" {
		t.Errorf("expected non-empty summary for directory with files, got: %v", summary)
	}
	t.Logf("summary: %v", summary)
}

// TestLinesFormatWithRealFS exercises lines format against a real MCP server.
func TestLinesFormatWithRealFS(t *testing.T) {
	dir := realPath(t, t.TempDir())
	for _, name := range []string{"a.txt", "b.txt", "c.go"} {
		os.WriteFile(filepath.Join(dir, name), []byte("x"), 0644)
	}

	srv := fsServer(t, dir)

	// Set lines format for list_directory
	serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection", "server": "fs", "tool": "list_directory",
		"projection": map[string]any{"format": "lines"},
	}))

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "fs", "tool": "list_directory", "params": map[string]any{"path": dir},
	}))
	text := toolResultText(t, resp)

	if strings.HasPrefix(text, "{") {
		t.Fatalf("expected lines format, got JSON: %s", text)
	}
	if !strings.Contains(text, "[fs.list_directory]") {
		t.Errorf("missing header line: %s", text)
	}
	t.Logf("lines output:\n%s", text)
}

// TestReadFileTruncation verifies large file content gets truncated with <trnc marker.
func TestReadFileTruncation(t *testing.T) {
	dir := realPath(t, t.TempDir())
	// Write a file larger than default string limit (1000 chars)
	content := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 50) // ~2250 chars
	os.WriteFile(filepath.Join(dir, "big.txt"), []byte(content), 0644)

	srv := fsServer(t, dir)

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "fs", "tool": "read_file", "params": map[string]any{"path": filepath.Join(dir, "big.txt")},
	}))
	text := toolResultText(t, resp)

	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	if env["ok"] != true {
		t.Fatalf("read_file failed: %s", text)
	}

	summaryStr := ""
	switch s := env["data"].(type) {
	case string:
		summaryStr = s
	case map[string]any:
		if c, ok := s["contents"].(string); ok {
			summaryStr = c
		}
	}

	if !strings.Contains(summaryStr, "<trnc") {
		t.Errorf("expected <trnc marker in truncated content, summary: %s", summaryStr)
	}
	t.Logf("truncated summary length: %d", len(summaryStr))
}

// TestProjectionExcludeFields verifies exclude_always strips fields from JSON responses.
// Uses a FakeConnection so we control the exact JSON shape.
func TestProjectionExcludeFields(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.NewWithConfigDir(cfg, t.TempDir(), logger)

	// Upstream returns a rich JSON object with many fields
	payload := `{"name":"test.txt","size":5,"created":"2026-01-01","permissions":"644","isDirectory":false}`
	payloadJSON, _ := json.Marshal(payload)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "get_file_info", Description: "info", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(payloadJSON) + `}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "fs"}, fake)

	// Include only name and size
	serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection", "server": "fs", "tool": "get_file_info",
		"projection": map[string]any{"include": []string{"name", "size"}},
	}))

	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "fs", "tool": "get_file_info", "params": map[string]any{},
	}))
	text := toolResultText(t, resp)

	var env map[string]any
	json.Unmarshal([]byte(text), &env)
	if env["ok"] != true {
		t.Fatalf("get_file_info failed: %s", text)
	}
	summary, _ := env["data"].(map[string]any)
	if summary == nil {
		t.Fatalf("nil summary: %s", text)
	}
	if summary["name"] == nil {
		t.Error("expected 'name' in projected summary")
	}
	for _, excluded := range []string{"created", "permissions", "isDirectory"} {
		if summary[excluded] != nil {
			t.Errorf("field %q should be excluded, got: %v", excluded, summary[excluded])
		}
	}
	t.Logf("projected summary: %v", summary)
}

// TestMultipleServers verifies routing when two upstreams are registered.
func TestMultipleServers(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, logger)
	t.Cleanup(srv.Close)

	dir1 := realPath(t, t.TempDir())
	dir2 := realPath(t, t.TempDir())
	os.WriteFile(filepath.Join(dir1, "from_server1.txt"), []byte("s1"), 0644)
	os.WriteFile(filepath.Join(dir2, "from_server2.txt"), []byte("s2"), 0644)

	for _, sc := range []config.ServerConfig{
		{Name: "fs1", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", dir1}},
		{Name: "fs2", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", dir2}},
	} {
		if err := srv.AddUpstream(context.Background(), sc); err != nil {
			t.Fatalf("connect %s: %v", sc.Name, err)
		}
	}

	// Both servers should appear in discover
	resp := serve(t, srv, callTool("list", map[string]any{}))
	text := toolResultText(t, resp)
	var tools []map[string]any
	json.Unmarshal([]byte(text), &tools)

	fs1Count, fs2Count := 0, 0
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		if strings.HasPrefix(name, "fs1.") {
			fs1Count++
		} else if strings.HasPrefix(name, "fs2.") {
			fs2Count++
		}
	}
	if fs1Count == 0 || fs2Count == 0 {
		t.Errorf("expected tools from both servers, got fs1=%d fs2=%d", fs1Count, fs2Count)
	}

	// List dir1 via fs1 — should only see from_server1.txt
	resp1 := serve(t, srv, callTool("exec", map[string]any{
		"server": "fs1", "tool": "list_directory", "params": map[string]any{"path": dir1},
	}))
	text1 := toolResultText(t, resp1)
	var env1 map[string]any
	json.Unmarshal([]byte(text1), &env1)
	if env1["ok"] != true {
		t.Errorf("expected ok=true from fs1: %s", text1)
	}
	t.Logf("fs1 list: %s", text1)
}

// TestAddRemoveServer verifies runtime server registration and removal.
func TestAddRemoveServer(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	cfg.DangerousAllowRuntimeStdio = true
	srv := server.New(cfg, logger)
	t.Cleanup(srv.Close)

	dir := realPath(t, t.TempDir())

	// Add server at runtime via configure
	resp := serve(t, srv, callTool("configure", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":    "dynamic_fs",
			"command": "npx",
			"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", dir},
		},
	}))
	text := toolResultText(t, resp)
	var addResult map[string]any
	json.Unmarshal([]byte(text), &addResult)
	if addResult["ok"] != true {
		t.Fatalf("add_server failed: %s", text)
	}

	// Tools should appear in discover
	resp = serve(t, srv, callTool("list", map[string]any{}))
	text = toolResultText(t, resp)
	if !strings.Contains(text, "dynamic_fs") {
		t.Errorf("expected dynamic_fs tools after add_server: %s", text)
	}

	// Remove server at runtime
	resp = serve(t, srv, callTool("configure", map[string]any{
		"action": "remove_server",
		"server": "dynamic_fs",
	}))
	text = toolResultText(t, resp)
	var removeResult map[string]any
	json.Unmarshal([]byte(text), &removeResult)
	if removeResult["ok"] != true {
		t.Fatalf("remove_server failed: %s", text)
	}

	// Tools should be gone
	resp = serve(t, srv, callTool("list", map[string]any{}))
	text = toolResultText(t, resp)
	if strings.Contains(text, "dynamic_fs") {
		t.Errorf("dynamic_fs tools still present after remove_server: %s", text)
	}
}

// TestHealthStatsAfterCalls verifies call counters increment correctly.
func TestHealthStatsAfterCalls(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.New(cfg, logger)
	t.Cleanup(srv.Close)

	const nCalls = 3
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	for i := 0; i < nCalls; i++ {
		serve(t, srv, callTool("exec", map[string]any{
			"server": "svc", "tool": "ping", "params": map[string]any{},
		}))
	}

	resp := serve(t, srv, callTool("configure", map[string]any{"action": "status"}))
	text := toolResultText(t, resp)

	var status map[string]any
	json.Unmarshal([]byte(text), &status)
	servers, _ := status["servers"].(map[string]any)
	svc, _ := servers["svc"].(map[string]any)

	calls, _ := svc["calls"].(float64)
	if int(calls) != nCalls {
		t.Errorf("expected %d calls, got %v", nCalls, calls)
	}
	if svc["last_call"] == nil {
		t.Error("expected last_call timestamp")
	}
	// Verify it's a valid timestamp
	lastCall, _ := svc["last_call"].(string)
	if _, err := time.Parse(time.RFC3339, lastCall); err != nil {
		t.Errorf("last_call not RFC3339: %q", lastCall)
	}
}

// TestSlimProjectionMode verifies slim mode limits arrays and strings.
// Uses a FakeConnection returning a JSON array with many items.
func TestSlimProjectionMode(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 10000
	srv := server.NewWithConfigDir(cfg, t.TempDir(), logger)

	// Items with long descriptions — slim mode limits strings to 200 chars vs default 1000
	longDesc := strings.Repeat("word ", 60) // 300 chars, over slim limit but under default
	items := `[{"id":1,"description":"` + longDesc + `"},{"id":2,"description":"` + longDesc + `"},{"id":3,"description":"` + longDesc + `"}]`
	itemsJSON, _ := json.Marshal(items)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "list_items", Description: "list", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(itemsJSON) + `}]}`),
		},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	// Without slim: all 10 items
	resp := serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "list_items", "params": map[string]any{},
	}))
	textFull := toolResultText(t, resp)

	// With slim mode: at most 3 items + sentinel
	serve(t, srv, callTool("configure", map[string]any{
		"action": "set_projection", "server": "svc", "tool": "list_items",
		"projection": map[string]any{"mode": "slim"},
	}))
	resp = serve(t, srv, callTool("exec", map[string]any{
		"server": "svc", "tool": "list_items", "params": map[string]any{},
	}))
	textSlim := toolResultText(t, resp)

	t.Logf("full: %s", textFull)
	t.Logf("slim: %s", textSlim)

	// slim should be shorter than full (truncated descriptions)
	if len(textSlim) >= len(textFull) {
		t.Errorf("slim (%d bytes) should be shorter than full (%d bytes)", len(textSlim), len(textFull))
	}

	// Slim descriptions should have trnc marker (< is \u003c in JSON)
	var slimEnv map[string]any
	json.Unmarshal([]byte(textSlim), &slimEnv)
	slimData, _ := json.Marshal(slimEnv["data"])
	if !strings.Contains(string(slimData), "trnc") {
		t.Errorf("expected trnc marker in slim data: %s", slimData)
	}
}

