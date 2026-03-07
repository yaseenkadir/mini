package server_test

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

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
)

// TestWithRealFilesystemMCP runs against the actual @modelcontextprotocol/server-filesystem.
// Skipped if npx is unavailable.
func TestWithRealFilesystemMCP(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	allowedDir := realPath(t, t.TempDir())
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = allowedDir
	cfg.InlineThreshold = 500

	srv := server.New(cfg, logger)
	defer srv.Close()

	sc := config.ServerConfig{
		Name:    "fs",
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", allowedDir},
		Permissions: &config.PermissionsConfig{
			Protected: []string{"write_file", "create_directory", "move_file", "delete_file"},
		},
	}

	if err := srv.AddUpstream(ctx, sc); err != nil {
		t.Fatalf("connect to filesystem MCP: %v", err)
	}

	t.Run("discover lists filesystem tools", func(t *testing.T) {
		resp := serve(t, srv, callTool("discover", map[string]any{}))
		text := toolResultText(t, resp)

		var tools []map[string]any
		if err := json.Unmarshal([]byte(text), &tools); err != nil {
			t.Fatalf("discover not JSON: %v\n%s", err, text)
		}
		if len(tools) == 0 {
			t.Error("expected filesystem tools, got none")
		}
		t.Logf("discovered %d tools", len(tools))
		for _, tool := range tools {
			t.Logf("  %s", tool["name"])
		}
	})

	t.Run("execute list_directory returns envelope", func(t *testing.T) {
		resp := serve(t, srv, callTool("execute", map[string]any{
			"server": "fs",
			"tool":   "list_directory",
			"params": map[string]any{"path": allowedDir},
		}))

		text := toolResultText(t, resp)
		t.Logf("envelope: %s", text)

		var env map[string]any
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatalf("result not JSON: %v\n%s", err, text)
		}
		if env["ok"] != true {
			t.Errorf("expected ok=true, got: %v\nfull: %s", env["ok"], text)
		}
	})

	t.Run("execute write_file rejected without execute_protected", func(t *testing.T) {
		resp := serve(t, srv, callTool("execute", map[string]any{
			"server": "fs",
			"tool":   "write_file",
			"params": map[string]any{"path": "/tmp/test.txt", "content": "hello"},
		}))

		text := toolResultText(t, resp)
		if !strings.Contains(text, "execute_protected") {
			t.Errorf("expected execute_protected error, got: %s", text)
		}
	})

	t.Run("discover detail returns schema", func(t *testing.T) {
		resp := serve(t, srv, callTool("discover", map[string]any{
			"tool":   "fs.list_directory",
			"detail": true,
		}))

		text := toolResultText(t, resp)
		var detail map[string]any
		if err := json.Unmarshal([]byte(text), &detail); err != nil {
			t.Fatalf("detail not JSON: %v", err)
		}
		if detail["inputSchema"] == nil {
			t.Error("expected inputSchema in detail")
		}
		t.Logf("schema: %v", detail["inputSchema"])
	})

	t.Run("configure status shows fs server", func(t *testing.T) {
		resp := serve(t, srv, callTool("configure", map[string]any{"action": "status"}))
		text := toolResultText(t, resp)

		var status map[string]any
		json.Unmarshal([]byte(text), &status)
		servers, _ := status["servers"].(map[string]any)
		if servers["fs"] == nil {
			t.Errorf("expected fs in servers: %s", text)
		}
		t.Logf("status: %s", text)
	})
}

// TestWithRealFilesystemMCP_WriteProtected verifies that write operations
// go through execute_protected with approval.
func TestWithRealFilesystemMCP_WriteProtected(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()

	srv := server.New(cfg, logger)
	srv.SetApprovalHandler(approvalFor(t))
	defer srv.Close()

	tmpDir := realPath(t, t.TempDir())
	sc := config.ServerConfig{
		Name:    "fs",
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", tmpDir},
		Permissions: &config.PermissionsConfig{
			Protected: []string{"write_file", "create_directory", "delete_file", "move_file"},
		},
	}
	if err := srv.AddUpstream(ctx, sc); err != nil {
		t.Fatalf("connect: %v", err)
	}

	testFile := filepath.Join(tmpDir, "hello.txt")
	resp := serve(t, srv, callTool("execute_protected", map[string]any{
		"server": "fs",
		"tool":   "write_file",
		"params": map[string]any{"path": testFile, "content": "hello from minimcp"},
	}))

	text := toolResultText(t, resp)
	t.Logf("write_file result: %s", text)

	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if env["ok"] != true {
		t.Errorf("write_file failed: %s", text)
	}

	// Verify file was actually written
	data, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("file not written: %v", err)
	}
	t.Logf("file content: %s", data)
}

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return real
}


// approvalFor returns an auto-approve handler that logs approvals during testing.
type testApprover struct{ t *testing.T }

func approvalFor(t *testing.T) *testApprover { return &testApprover{t} }

func (a *testApprover) RequestApproval(_ context.Context, server, tool string, params map[string]any) error {
	a.t.Logf("[approval] auto-approving %s.%s params=%v", server, tool, params)
	return nil
}
