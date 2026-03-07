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
