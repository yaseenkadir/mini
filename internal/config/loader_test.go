package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, servers, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InlineThreshold != 500 {
		t.Errorf("expected default inline threshold 500, got %d", cfg.InlineThreshold)
	}
	if len(servers) != 0 {
		t.Errorf("expected no servers, got %d", len(servers))
	}
}

func TestLoadMainConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config.yaml"), `
log_level: debug
inline_threshold: 200
`)
	cfg, _, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("expected debug, got %s", cfg.LogLevel)
	}
	if cfg.InlineThreshold != 200 {
		t.Errorf("expected 200, got %d", cfg.InlineThreshold)
	}
}

func TestLoadServerConfigs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "servers", "ci.yaml"), `
name: ci
command: npx
args: ["-y", "@buildkite/mcp-server"]
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(servers))
	}
	if servers[0].Name != "ci" {
		t.Errorf("expected server name ci, got %s", servers[0].Name)
	}
}

func TestLoadInlineServers(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config.yaml"), `
servers:
  - name: fs
    command: npx
    args: ["-y", "@modelcontextprotocol/server-filesystem", "/tmp"]
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Name != "fs" {
		t.Errorf("expected fs server, got %v", servers)
	}
}

func TestLoadMalformedMainConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config.yaml"), `not: valid: yaml: [`)
	_, _, err := config.Load(dir)
	if err == nil {
		t.Error("expected error for malformed main config.yaml")
	}
}

func TestLoadMalformedServerConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "servers", "bad.yaml"), `not: valid: yaml: [`)
	_, _, err := config.Load(dir)
	if err == nil {
		t.Error("expected error for malformed server config")
	}
}

func TestLoadMissingConfigDir_usesDefaults(t *testing.T) {
	dir := t.TempDir()
	// dir exists but has no config.yaml → should return defaults without error
	cfg, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error for missing config.yaml: %v", err)
	}
	if cfg.InlineThreshold != 500 {
		t.Errorf("expected default inline_threshold=500, got %d", cfg.InlineThreshold)
	}
	if len(servers) != 0 {
		t.Errorf("expected no servers, got %d", len(servers))
	}
}

func TestLoadProjectionConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "servers", "gh.yaml"), `name: gh
command: gh-mcp`)
	writeFile(t, filepath.Join(dir, "projections", "gh.yaml"), `
list_issues:
  include: [number, title]
  array_limits:
    labels: 3
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(servers))
	}
	proj := servers[0].Projections
	if proj == nil {
		t.Fatal("expected projections to be loaded")
	}
	if proj["list_issues"] == nil {
		t.Fatal("expected list_issues projection")
	}
	if len(proj["list_issues"].Include) != 2 {
		t.Errorf("expected 2 include fields, got %v", proj["list_issues"].Include)
	}
}

func TestLoadProjectionMerges_dirWinsOverInline(t *testing.T) {
	dir := t.TempDir()
	// Server config has inline projection
	writeFile(t, filepath.Join(dir, "servers", "svc.yaml"), `name: svc
command: my-mcp
projections:
  my_tool:
    include: [inline_field]
`)
	// Projection dir overrides with different config
	writeFile(t, filepath.Join(dir, "projections", "svc.yaml"), `
my_tool:
  include: [dir_field]
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	proj := servers[0].Projections["my_tool"]
	if proj == nil {
		t.Fatal("expected projection")
	}
	// Dir config wins
	if len(proj.Include) != 1 || proj.Include[0] != "dir_field" {
		t.Errorf("expected dir projection to win, got include=%v", proj.Include)
	}
}

func TestLoadActions_basic(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "actions", "my_prs.yaml"), `
name: my_prs
description: My open PRs
server: gh
tool: list_pull_requests
default_args:
  state: open
  author: "@me"
`)
	actions, err := config.LoadActions(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(actions))
	}
	if actions[0].Name != "my_prs" {
		t.Errorf("expected name=my_prs, got %q", actions[0].Name)
	}
	if actions[0].DefaultArgs["state"] != "open" {
		t.Errorf("expected state=open in default_args, got %v", actions[0].DefaultArgs["state"])
	}
}

func TestLoadActions_nameFromFilename(t *testing.T) {
	dir := t.TempDir()
	// action file with no name field → name derived from filename
	writeFile(t, filepath.Join(dir, "actions", "my_action.yaml"), `
server: gh
tool: list_issues
`)
	actions, err := config.LoadActions(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("expected 1 action")
	}
	if actions[0].Name != "my_action" {
		t.Errorf("expected name from filename, got %q", actions[0].Name)
	}
}

func TestLoadActions_emptyDir(t *testing.T) {
	dir := t.TempDir()
	actions, err := config.LoadActions(dir)
	if err != nil {
		t.Fatalf("unexpected error for empty dir: %v", err)
	}
	if len(actions) != 0 {
		t.Errorf("expected 0 actions, got %d", len(actions))
	}
}

func TestLoadServerConfig_withAuth(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "servers", "notion.yaml"), `
name: notion
transport: http
url: https://mcp.notion.com
auth:
  type: oauth2
  client_id: abc123
  token_url: https://api.notion.com/v1/oauth/token
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("expected 1 server")
	}
	if servers[0].Auth == nil {
		t.Fatal("expected auth config to be loaded")
	}
	if servers[0].Auth.Type != "oauth2" {
		t.Errorf("expected auth type oauth2, got %q", servers[0].Auth.Type)
	}
	if servers[0].Auth.ClientID != "abc123" {
		t.Errorf("expected client_id=abc123, got %q", servers[0].Auth.ClientID)
	}
}

func TestLoadServerConfig_withPermissions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "servers", "ci.yaml"), `
name: ci
command: mcp-ci
permissions:
  default: open
  protected: [deleteProject, clearCache]
  hidden: [internalDebug]
`)
	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if servers[0].Permissions == nil {
		t.Fatal("expected permissions to be loaded")
	}
	perm := servers[0].Permissions
	if len(perm.Protected) != 2 {
		t.Errorf("expected 2 protected tools, got %v", perm.Protected)
	}
	if len(perm.Hidden) != 1 || perm.Hidden[0] != "internalDebug" {
		t.Errorf("expected 1 hidden tool, got %v", perm.Hidden)
	}
}

func TestLoad_deduplicatesDuplicateServerNames(t *testing.T) {
	dir := t.TempDir()
	// Same server name appears in servers/ dir and in config.yaml
	writeFile(t, filepath.Join(dir, "servers", "svc.yaml"), "name: svc\ncommand: my-mcp\n")
	writeFile(t, filepath.Join(dir, "config.yaml"), "servers:\n  - name: svc\n    command: other-mcp\n")

	_, servers, err := config.Load(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(servers) != 1 {
		t.Errorf("expected 1 server after dedup, got %d", len(servers))
	}
	if servers[0].Command != "my-mcp" {
		t.Errorf("expected dir server to win (command=my-mcp), got %q", servers[0].Command)
	}
}

func TestDefaultConfig_hasExpectedValues(t *testing.T) {
	cfg := config.DefaultConfig()
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"InlineThreshold", cfg.InlineThreshold, 500},
		{"DefaultArrayLimit", cfg.DefaultArrayLimit, 3},
		{"DefaultDepthLimit", cfg.DefaultDepthLimit, 3},
		{"DefaultStringLimit", cfg.DefaultStringLimit, 1000},
		{"LogLevel", cfg.LogLevel, "info"},
		{"ListenMode", cfg.ListenMode, "stdio"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: expected %v, got %v", c.name, c.want, c.got)
		}
	}
	if len(cfg.ContentFields) == 0 {
		t.Error("expected non-empty default content fields")
	}
}
