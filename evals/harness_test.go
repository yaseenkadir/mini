//go:build evals

// Run: go test -tags evals ./evals/... -v -timeout 300s
package evals_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	minimcpBin  string
	fakemcpBin  string
	fixturesDir string
)

func TestMain(m *testing.M) {
	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..")
	fixturesDir = filepath.Join(root, "benchmarks", "fixtures")

	var err error
	minimcpBin, err = buildBin(root, "minimcp", "./cmd/minimcp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "build minimcp:", err)
		os.Exit(1)
	}
	fakemcpBin, err = buildBin(root, "fakemcp", "./test/fakemcp", "-tags", "integration")
	if err != nil {
		fmt.Fprintln(os.Stderr, "build fakemcp:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func buildBin(root, name, pkg string, extraFlags ...string) (string, error) {
	tmp, err := os.MkdirTemp("", "minimcp-evals-*")
	if err != nil {
		return "", err
	}
	out := filepath.Join(tmp, name)
	args := []string{"build"}
	args = append(args, extraFlags...)
	args = append(args, "-o", out, pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%v\n%s", err, b)
	}
	return out, nil
}

type ClaudeResult struct {
	Text             string
	InputTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
	OutputTokens     int
	TotalCostUSD     float64
	Turns            int
	WorkDir          string
}

func (r ClaudeResult) EffectiveInputTokens() int {
	return r.InputTokens + r.CacheReadTokens + r.CacheWriteTokens
}

type TripleResult struct {
	Raw   ClaudeResult
	JSON  ClaudeResult
	Lines ClaudeResult
}

// Savings use EffectiveInputTokens because tool definitions land in the cache
// and would appear as zero-cost if we only counted non-cached input tokens.
func logTriple(t *testing.T, label string, r TripleResult) {
	t.Helper()
	savJSON, savLines := 0.0, 0.0
	rawEff := r.Raw.EffectiveInputTokens()
	if rawEff > 0 {
		savJSON = float64(rawEff-r.JSON.EffectiveInputTokens()) / float64(rawEff) * 100
		savLines = float64(rawEff-r.Lines.EffectiveInputTokens()) / float64(rawEff) * 100
	}
	t.Logf("\n╔══ Token Report: %s ══╗", label)
	t.Logf("  Raw           %6d effective in (%d+%d+%d) + %4d out  $%.4f  (%d turns)",
		rawEff, r.Raw.InputTokens, r.Raw.CacheReadTokens, r.Raw.CacheWriteTokens,
		r.Raw.OutputTokens, r.Raw.TotalCostUSD, r.Raw.Turns)
	t.Logf("  Minimcp JSON  %6d effective in (%d+%d+%d) + %4d out  $%.4f  (%d turns)  %.1f%% saved",
		r.JSON.EffectiveInputTokens(), r.JSON.InputTokens, r.JSON.CacheReadTokens, r.JSON.CacheWriteTokens,
		r.JSON.OutputTokens, r.JSON.TotalCostUSD, r.JSON.Turns, savJSON)
	t.Logf("  Minimcp Lines %6d effective in (%d+%d+%d) + %4d out  $%.4f  (%d turns)  %.1f%% saved",
		r.Lines.EffectiveInputTokens(), r.Lines.InputTokens, r.Lines.CacheReadTokens, r.Lines.CacheWriteTokens,
		r.Lines.OutputTokens, r.Lines.TotalCostUSD, r.Lines.Turns, savLines)
	t.Logf("╚══════════════════════════════════════╝")
	t.Logf("[raw]   %s", r.Raw.Text)
	t.Logf("[json]  %s", r.JSON.Text)
	t.Logf("[lines] %s", r.Lines.Text)
}

type evalParams struct {
	servers      map[string]string
	allowedTools string
	workSrcDir   string
}

func runTriple(t *testing.T, p evalParams, task string) TripleResult {
	t.Helper()
	rawCfg := rawMCPConfig(t, p.servers)
	jsonCfg := minimcpConfig(t, p.servers, "json")
	linesCfg := minimcpConfig(t, p.servers, "lines")
	rawTools := rawAllowedTools(p.servers, p.allowedTools)
	proxyTools := minimcpAllowedTools(p.allowedTools)
	return TripleResult{
		Raw:   runClaude(t, rawCfg, rawTools, freshWorkDir(t, p.workSrcDir), task),
		JSON:  runClaude(t, jsonCfg, proxyTools, freshWorkDir(t, p.workSrcDir), task),
		Lines: runClaude(t, linesCfg, proxyTools, freshWorkDir(t, p.workSrcDir), task),
	}
}

func minimcpAllowedTools(extraBuiltins string) string {
	tools := "mcp__minimcp__list,mcp__minimcp__exec,mcp__minimcp__exec_protected,mcp__minimcp__configure"
	if extraBuiltins != "" {
		tools += "," + extraBuiltins
	}
	return tools
}

// Claude requires explicit tool names; glob patterns like mcp__server__* are not supported.
func rawAllowedTools(servers map[string]string, extraBuiltins string) string {
	var names []string
	for serverName, dir := range servers {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				tool := strings.TrimSuffix(e.Name(), ".json")
				names = append(names, "mcp__"+serverName+"__"+tool)
			}
		}
	}
	if extraBuiltins != "" {
		names = append(names, extraBuiltins)
	}
	return strings.Join(names, ",")
}

func freshWorkDir(t *testing.T, workSrcDir string) string {
	t.Helper()
	if workSrcDir == "" {
		return ""
	}
	d, err := os.MkdirTemp("", "minimcp-eval-*")
	if err != nil {
		t.Fatal("mktemp workdir:", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("workdir preserved for debugging: %s", d)
			return
		}
		os.RemoveAll(d) //nolint:errcheck
	})
	if err := copyDir(workSrcDir, d); err != nil {
		t.Fatal("copy workdir:", err)
	}
	return d
}

func runClaude(t *testing.T, mcpConfigFile, allowedTools, workDir, task string) ClaudeResult {
	t.Helper()
	// task before variadic flags: the CLI parser would otherwise consume it as part of a flag argument.
	args := []string{"--print", "--output-format", "json", task}
	args = append(args,
		"--strict-mcp-config",
		"--mcp-config", mcpConfigFile,
		"--no-session-persistence",
	)
	args = append(args, "--allowedTools", allowedTools)
	if workDir != "" {
		args = append(args, "--add-dir", workDir)
	}

	cmd := exec.Command("claude", args...)
	// Avoid inheriting the minimcp CLAUDE.md from the project root; every eval runs in the fake repo instead.
	evalCWD := workDir
	if evalCWD == "" {
		evalCWD = freshWorkDir(t, repoDir())
	}
	cmd.Dir = evalCWD
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf

	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	select {
	case err := <-done:
		if errBuf.Len() > 0 {
			t.Logf("claude stderr: %s", errBuf.String())
		}
		if err != nil {
			t.Fatalf("claude: %v", err)
		}
	case <-time.After(120 * time.Second):
		cmd.Process.Kill() //nolint:errcheck
		t.Fatal("claude eval timed out after 120s")
	}
	result := parseClaudeResult(out.String())
	result.WorkDir = workDir
	return result
}

func parseClaudeResult(output string) ClaudeResult {
	var data struct {
		Result    string  `json:"result"`
		TotalCost float64 `json:"total_cost_usd"`
		NumTurns  int     `json:"num_turns"`
		Usage     struct {
			InputTokens      int `json:"input_tokens"`
			CacheReadTokens  int `json:"cache_read_input_tokens"`
			CacheWriteTokens int `json:"cache_creation_input_tokens"`
			OutputTokens     int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(output), &data); err != nil {
		return ClaudeResult{Text: output}
	}
	return ClaudeResult{
		Text:             data.Result,
		InputTokens:      data.Usage.InputTokens,
		CacheReadTokens:  data.Usage.CacheReadTokens,
		CacheWriteTokens: data.Usage.CacheWriteTokens,
		OutputTokens:     data.Usage.OutputTokens,
		TotalCostUSD:     data.TotalCost,
		Turns:            data.NumTurns,
	}
}

func rawMCPConfig(t *testing.T, servers map[string]string) string {
	t.Helper()
	mcpServers := make(map[string]any, len(servers))
	for name, fixtureDir := range servers {
		mcpServers[name] = map[string]any{
			"command": fakemcpBin,
			"args":    []string{"--fixtures", fixtureDir},
		}
	}
	return writeMCPConfig(t, map[string]any{"mcpServers": mcpServers})
}

func minimcpConfig(t *testing.T, servers map[string]string, format string) string {
	t.Helper()
	configDir := t.TempDir()
	cfg := fmt.Sprintf("inline_threshold: 50000\nresponse_format: %s\n", format)
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	serverDir := filepath.Join(configDir, "servers")
	if err := os.MkdirAll(serverDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, fixtureDir := range servers {
		yaml := "name: " + name + "\ncommand: " + fakemcpBin + "\nargs:\n  - --fixtures\n  - " + fixtureDir + "\n"
		if err := os.WriteFile(filepath.Join(serverDir, name+".yaml"), []byte(yaml), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return writeMCPConfig(t, map[string]any{
		"mcpServers": map[string]any{
			"minimcp": map[string]any{
				"command": minimcpBin,
				"args":    []string{"--config", configDir, "serve", "--standalone", "--log-level", "error"},
			},
		},
	})
}

func writeMCPConfig(t *testing.T, cfg map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(cfg)
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func repoDir() string {
	_, thisFile, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(thisFile), "repo")
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}
