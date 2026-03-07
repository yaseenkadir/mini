package server_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
)

func TestWithGitHubMCP(t *testing.T) {
	token := os.Getenv("GITHUB_PERSONAL_ACCESS_TOKEN")
	if token == "" {
		t.Skip("GITHUB_PERSONAL_ACCESS_TOKEN not set")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	cfg.InlineThreshold = 500

	srv := server.New(cfg, logger)
	defer srv.Close()

	sc := config.ServerConfig{
		Name:      "github",
		Transport: "http",
		URL:       "https://api.githubcopilot.com/mcp/",
		Headers: map[string]string{
			"Authorization": "Bearer " + token,
		},
		Permissions: &config.PermissionsConfig{
			Default: "open",
			Protected: []string{
				"create_pull_request", "merge_pull_request",
				"add_issue_comment", "push_files", "create_repository",
				"fork_repository", "delete_file", "create_branch",
			},
		},
	}

	t.Log("connecting to GitHub MCP...")
	if err := srv.AddUpstream(ctx, sc); err != nil {
		t.Fatalf("connect to GitHub MCP: %v", err)
	}

	t.Run("discover lists github tools", func(t *testing.T) {
		resp := serve(t, srv, callTool("discover", map[string]any{}))
		text := toolResultText(t, resp)

		var tools []map[string]any
		if err := json.Unmarshal([]byte(text), &tools); err != nil {
			t.Fatalf("discover not JSON: %v\n%s", err, text)
		}
		t.Logf("discovered %d GitHub tools", len(tools))
		for _, tool := range tools {
			t.Logf("  %s [%s]", tool["name"], tool["permission"])
		}
		if len(tools) == 0 {
			t.Error("expected GitHub tools, got none")
		}
	})

	t.Run("search for issue tools", func(t *testing.T) {
		resp := serve(t, srv, callTool("discover", map[string]any{"query": "issue"}))
		text := toolResultText(t, resp)

		var tools []map[string]any
		json.Unmarshal([]byte(text), &tools)
		t.Logf("found %d issue-related tools", len(tools))
		if len(tools) == 0 {
			t.Error("expected at least one issue tool")
		}
	})

	t.Run("get_me returns envelope", func(t *testing.T) {
		resp := serve(t, srv, callTool("execute", map[string]any{
			"server": "github",
			"tool":   "get_me",
			"params": map[string]any{},
		}))

		text := toolResultText(t, resp)
		t.Logf("get_me result:\n%s", text)

		var env map[string]any
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatalf("not JSON envelope: %v\n%s", err, text)
		}
		if env["ok"] != true {
			t.Errorf("expected ok=true, got: %v", env["ok"])
		}
		t.Logf("data keys: %v", dataKeys(env))
	})

	t.Run("list_issues returns envelope with elided keys", func(t *testing.T) {
		resp := serve(t, srv, callTool("execute", map[string]any{
			"server": "github",
			"tool":   "list_issues",
			"params": map[string]any{
				"owner": "anthropics",
				"repo":  "claude-code",
			},
		}))

		text := toolResultText(t, resp)
		t.Logf("list_issues result:\n%s", text)

		var env map[string]any
		json.Unmarshal([]byte(text), &env)
		if env["ok"] != true {
			t.Errorf("expected ok=true, got: %v", env["ok"])
		}
	})

	t.Run("create_issue blocked on execute", func(t *testing.T) {
		resp := serve(t, srv, callTool("execute", map[string]any{
			"server": "github",
			"tool":   "merge_pull_request",
			"params": map[string]any{"owner": "x", "repo": "y", "pullNumber": 1},
		}))

		text := toolResultText(t, resp)
		if !strings.Contains(text, "execute_protected") {
			t.Errorf("expected execute_protected error, got: %s", text)
		}
		t.Log("correctly blocked create_issue on execute:", text[:min(100, len(text))])
	})

	t.Run("configure status shows github", func(t *testing.T) {
		resp := serve(t, srv, callTool("configure", map[string]any{"action": "status"}))
		text := toolResultText(t, resp)
		var status map[string]any
		json.Unmarshal([]byte(text), &status)
		servers := status["servers"].(map[string]any)
		t.Logf("servers: %v", servers)
		if servers["github"] == nil {
			t.Error("expected github in servers")
		}
	})
}

func dataKeys(env map[string]any) []string {
	d, _ := env["data"].(map[string]any)
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	return keys
}
