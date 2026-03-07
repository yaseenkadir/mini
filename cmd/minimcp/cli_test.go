//go:build integration

package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func minimcpBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("MINIMCP_BIN")
	if bin == "" {
		// Try building it on the fly if running from the source tree.
		tmp := t.TempDir()
		out := filepath.Join(tmp, "minimcp")
		cmd := exec.Command("go", "build", "-o", out, ".")
		cmd.Dir = "."
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("could not build minimcp: %v\n%s", err, b)
		}
		return out
	}
	return bin
}

func run(t *testing.T, bin, configDir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	a := append([]string{"--config", configDir}, args...)
	cmd := exec.Command(bin, a...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	stdout = outBuf.String()
	stderr = errBuf.String()
	code = 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("run %v: %v", args, err)
		}
	}
	return
}

func TestCLI_ls_empty(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	stdout, _, code := run(t, bin, cfg, "ls")
	if code != 0 {
		t.Errorf("ls with empty config should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "no servers") {
		t.Errorf("expected 'no servers' in output, got: %q", stdout)
	}
}

func TestCLI_add_and_ls(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	_, _, code := run(t, bin, cfg, "add", "myserver", "--url", "http://localhost:9999")
	if code != 0 {
		t.Fatalf("add should exit 0, got %d", code)
	}

	serverFile := filepath.Join(cfg, "servers", "myserver.yaml")
	if _, err := os.Stat(serverFile); err != nil {
		t.Errorf("expected servers/myserver.yaml to exist: %v", err)
	}

	stdout, _, code := run(t, bin, cfg, "ls")
	if code != 0 {
		t.Errorf("ls after add should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "myserver") {
		t.Errorf("expected 'myserver' in ls output, got: %q", stdout)
	}
	if !strings.Contains(stdout, "http") {
		t.Errorf("expected 'http' transport in ls output, got: %q", stdout)
	}
}

func TestCLI_rm(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	run(t, bin, cfg, "add", "myserver", "--url", "http://localhost:9999")

	_, _, code := run(t, bin, cfg, "rm", "myserver")
	if code != 0 {
		t.Errorf("rm should exit 0, got %d", code)
	}

	stdout, _, _ := run(t, bin, cfg, "ls")
	if strings.Contains(stdout, "myserver") {
		t.Errorf("myserver should not appear in ls after rm, got: %q", stdout)
	}
}

func TestCLI_rm_nonexistent(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	_, _, code := run(t, bin, cfg, "rm", "ghost")
	if code == 0 {
		t.Error("rm of nonexistent server should exit non-zero")
	}
}

func TestCLI_add_invalidName(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	_, stderr, code := run(t, bin, cfg, "add", "bad/name", "--url", "http://localhost:9999")
	if code == 0 {
		t.Error("add with invalid name should exit non-zero")
	}
	if !strings.Contains(stderr, "invalid server name") {
		t.Errorf("expected 'invalid server name' in stderr, got: %q", stderr)
	}
}

func TestCLI_unknownCommand(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	_, _, code := run(t, bin, cfg, "boguscommand")
	if code != 2 {
		t.Errorf("unknown command should exit 2, got %d", code)
	}
}

func TestCLI_test_noServers(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	_, _, code := run(t, bin, cfg, "test")
	if code != 0 {
		t.Errorf("test with no servers should exit 0, got %d", code)
	}
}

func TestCLI_test_unreachableServer(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	run(t, bin, cfg, "add", "dead", "--url", "http://127.0.0.1:19999")

	stdout, _, code := run(t, bin, cfg, "test", "--timeout", "2s")
	if code == 0 {
		t.Error("test with unreachable server should exit non-zero")
	}
	if !strings.Contains(stdout, "FAIL") {
		t.Errorf("expected FAIL in output, got: %q", stdout)
	}
}

func TestCLI_bench_noFixtures(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	benchDir := t.TempDir()

	_, _, code := run(t, bin, cfg, "bench", "--bench-dir", benchDir)
	if code != 0 {
		t.Errorf("bench with empty dir should exit 0, got %d", code)
	}
}

func TestCLI_bench_withFixtures(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	benchDir := t.TempDir()

	// Write a minimal fixture
	fixtureDir := filepath.Join(benchDir, "fixtures", "testserver")
	os.MkdirAll(fixtureDir, 0755)
	os.WriteFile(filepath.Join(fixtureDir, "list_items.json"),
		[]byte(`[{"id":1,"title":"foo","body":"bar","node_id":"abc"}]`), 0644)

	projDir := filepath.Join(benchDir, "projections")
	os.MkdirAll(projDir, 0755)
	os.WriteFile(filepath.Join(projDir, "testserver.yaml"),
		[]byte("list_items:\n  include: [id, title]\n"), 0644)

	stdout, _, code := run(t, bin, cfg, "bench", "--bench-dir", benchDir)
	if code != 0 {
		t.Errorf("bench should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "testserver") {
		t.Errorf("expected server name in bench output, got: %q", stdout)
	}
	if !strings.Contains(stdout, "raw") || !strings.Contains(stdout, "projected") {
		t.Errorf("expected mode columns in bench output, got: %q", stdout)
	}
}

func TestCLI_init_createsStructure(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	_, _, code := run(t, bin, cfg, "init", "--yes")
	if code != 0 {
		t.Errorf("init should exit 0, got %d", code)
	}

	for _, sub := range []string{"servers", "projections", "actions", "responses", "tokens"} {
		d := filepath.Join(cfg, sub)
		if _, err := os.Stat(d); err != nil {
			t.Errorf("expected %s dir to exist after init: %v", sub, err)
		}
	}
}

func TestCLI_init_importFromClaude(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	// Write a fake Claude config
	claudeConfig := filepath.Join(t.TempDir(), "claude.json")
	claudeData, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"imported-server": map[string]any{
				"command": "npx",
				"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
			},
		},
	})
	os.WriteFile(claudeConfig, claudeData, 0644)

	_, _, code := run(t, bin, cfg, "init", "--yes", "--from", claudeConfig)
	if code != 0 {
		t.Errorf("init --from should exit 0, got %d", code)
	}

	serverFile := filepath.Join(cfg, "servers", "imported-server.yaml")
	if _, err := os.Stat(serverFile); err != nil {
		t.Errorf("expected imported-server.yaml to exist: %v", err)
	}
}

func TestCLI_bench_serverFilter(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()
	benchDir := t.TempDir()

	for _, srv := range []string{"alpha", "beta"} {
		dir := filepath.Join(benchDir, "fixtures", srv)
		os.MkdirAll(dir, 0755)
		os.WriteFile(filepath.Join(dir, "op.json"), []byte(`{"id":1}`), 0644)
	}

	stdout, _, code := run(t, bin, cfg, "bench", "--bench-dir", benchDir, "--server", "alpha")
	if code != 0 {
		t.Errorf("bench --server should exit 0, got %d", code)
	}
	if strings.Contains(stdout, "beta") {
		t.Errorf("--server alpha should filter out beta, got: %q", stdout)
	}
	if !strings.Contains(stdout, "alpha") {
		t.Errorf("expected alpha in output, got: %q", stdout)
	}
}

func TestCLI_serve_badConfig(t *testing.T) {
	bin := minimcpBin(t)
	cfg := t.TempDir()

	// Write invalid YAML to config.yaml
	os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte("not: valid: yaml: :::"), 0644)

	_, _, code := run(t, bin, cfg, "status")
	// status with bad YAML should fail gracefully (non-zero exit)
	if code == 0 {
		t.Error("status with invalid config.yaml should exit non-zero")
	}
}
