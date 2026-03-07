# minimcp Build Plan

Tracks implementation of benchmarks, CLI improvements, robustness features, and integration tests.

## Status

| # | Feature | Status |
|---|---------|--------|
| F1 | Default projection configs (10 MCPs) | ✅ done |
| F2 | Benchmark fixtures (10 MCPs) | ✅ done (filesystem verified against real MCP) |
| F3 | `internal/bench` package | ✅ done, 6 tests |
| F4 | `minimcp bench` CLI command | ✅ done |
| F5 | `minimcp init` wizard | ✅ done (Claude Code, Desktop, Cursor, Windsurf) |
| F6 | `minimcp test` CI-safe command | ✅ done |
| F7 | Graceful degradation (queue depth limit) | ✅ done (`max_pending_requests` config) |
| F8 | Robustness integration tests | ✅ done, 4 queue depth tests |
| F9 | CLI integration tests | 🔲 pending (needs MINIMCP_BIN) |

## Fixture accuracy note

Fixtures verified against real MCPs:
- **filesystem**: `list_directory` and `read_file` confirmed against `@modelcontextprotocol/server-filesystem` — real shape is plain text strings, not JSON objects. Projection updated accordingly.
- **github**: synthetic but based on GitHub REST API v3 spec (octokit-documented shapes). Needs a live token to verify and replace with real captures.
- **linear, slack, notion, jira, sentry, brave, postgres, puppeteer**: synthetic shapes based on published API docs. Should be replaced with real captures when credentials are available.

**To capture real fixtures:**
```bash
# Run a real MCP and capture its output
npx -y @modelcontextprotocol/server-filesystem /path <<'EOF'
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_directory","arguments":{"path":"/path"}}}
EOF
# Paste the content[0].text value into benchmarks/fixtures/<mcp>/<tool>.json
```

---

## F1: Default Projection Configs

10 YAML files in `benchmarks/projections/` covering the most common MCPs.
Each file is the same format as `~/.minimcp/projections/<server>.yaml`.

**Files:**
- `benchmarks/projections/github.yaml`
- `benchmarks/projections/filesystem.yaml`
- `benchmarks/projections/linear.yaml`
- `benchmarks/projections/slack.yaml`
- `benchmarks/projections/notion.yaml`
- `benchmarks/projections/jira.yaml`
- `benchmarks/projections/brave.yaml`
- `benchmarks/projections/postgres.yaml`
- `benchmarks/projections/puppeteer.yaml`
- `benchmarks/projections/sentry.yaml`

**Test coverage:** verified by F3 bench output + round-trip through config loader.

---

## F2: Benchmark Fixtures

Realistic JSON response shapes for each MCP's heavy tools.
Sized to reflect real upstream responses (20-30 item arrays, full text fields).

**Files:**
- `benchmarks/fixtures/github/list_pull_requests.json`
- `benchmarks/fixtures/github/search_code.json`
- `benchmarks/fixtures/github/list_issues.json`
- `benchmarks/fixtures/github/get_file_contents.json`
- `benchmarks/fixtures/filesystem/list_directory.json`
- `benchmarks/fixtures/filesystem/read_file.json`
- `benchmarks/fixtures/linear/list_issues.json`
- `benchmarks/fixtures/slack/conversations_history.json`
- `benchmarks/fixtures/notion/search.json`
- `benchmarks/fixtures/jira/search_issues.json`
- `benchmarks/fixtures/brave/brave_web_search.json`
- `benchmarks/fixtures/postgres/query.json`
- `benchmarks/fixtures/puppeteer/get_content.json`
- `benchmarks/fixtures/sentry/list_issues.json`

---

## F3: `internal/bench` Package

Loads fixtures, applies projections in 3 modes, returns token measurements.

**Modes:** `raw` / `projected` / `projected+stripped`
**Output:** `[]Result{Server, Tool, Mode, Tokens, Bytes}`

**Files:**
- `internal/bench/bench.go`
- `internal/bench/loader.go`
- `internal/bench/bench_test.go`

**Tests:**
- `TestMeasure_rawIsLargestTokenCount`
- `TestMeasure_projectionReducesTokens`
- `TestLoadFixtures_loadsExpectedCases`

---

## F4: `minimcp bench` CLI

Tabular output: raw / projected / stripped comparison per tool.

```
SERVER    TOOL                  MODE        TOKENS    BYTES     REDUCTION
github    list_pull_requests    raw         4821      14464     -
github    list_pull_requests    projected   1203      3610      75.0%
github    list_pull_requests    stripped    891       2674      81.5%
```

**Flags:** `--server NAME`, `--bench-dir PATH`

**Files:**
- `cmd/minimcp/bench.go`
- `cmd/minimcp/main.go` (add case + usage)

---

## F5: `minimcp init` Wizard

Interactive setup. Auto-detects AI agent configs across all major clients.

**Detected clients:**
| Client | Config path |
|--------|-------------|
| Claude Code | `~/.claude.json` |
| Claude Desktop (macOS) | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Claude Desktop (Windows) | `%APPDATA%/Claude/claude_desktop_config.json` |
| Claude Desktop (Linux) | `~/.config/Claude/claude_desktop_config.json` |
| Codex | `~/.codex/config.json` (OpenAI Codex CLI) |
| Gemini CLI | `~/.gemini/settings.json` |
| OpenWebUI / MoltBot | `~/.openwebui/config.json` |
| Cursor | `~/.cursor/mcp.json` |
| Windsurf | `~/.codeium/windsurf/mcp_config.json` |
| Zed | `~/.config/zed/settings.json` |

**Also supports non-interactive import:**
```bash
minimcp init --yes                         # accept all prompts, import all detected
minimcp init --from claude-code            # import only from Claude Code
minimcp init --from claude-desktop         # import only from Claude Desktop
minimcp init --from cursor                 # etc.
minimcp init --from /path/to/config.json  # arbitrary path
```

**Flow (interactive):**
1. Create `~/.minimcp/{servers,projections,actions,responses}/`
2. Detect all agent configs above
3. Prompt to import from each detected config
4. Print JSON snippet to add minimcp to each detected client config
5. Print setup summary

**Files:**
- `cmd/minimcp/init.go`
- `cmd/minimcp/main.go` (add case + usage)
- `cmd/minimcp/agentconfigs.go` (client detection + parsing per format)

**Tests:**
- `TestDetectAgentConfigs`
- `TestParseCodexConfig`
- `TestParseGeminiConfig`
- `TestRunInit_createsStructure`
- `TestRunInit_nonInteractive` (--yes flag, no stdin reads)

---

## F6: `minimcp test` CI Command

Strict health check. Exits 1 if any enabled upstream fails.
Different from `status`: no human prose, exits non-zero on failure.

```
PASS  github     http    42 tools  (1.2s)
FAIL  linear     http    connect: connection refused
2 passed, 1 failed
```

**Files:**
- `cmd/minimcp/test.go`
- `cmd/minimcp/main.go` (add case + usage)

**Tests:** covered by F9 CLI integration tests + internal logic tests.

---

## F7: Graceful Degradation — Queue Depth Limit

Per-upstream configurable max concurrent in-flight requests.
Uses a buffered channel semaphore in `upstreamServer`.
Requests beyond the limit get an immediate error, not a queue.

**Config:** `max_pending_requests: N` in server YAML (0 = unlimited, default).

**Files:**
- `internal/config/types.go` (add `MaxPendingRequests int`)
- `internal/server/upstream.go` (add semaphore, check in `callTool`)

**Tests:**
- `TestQueueDepthLimit_rejectsWhenFull`
- `TestQueueDepthLimit_zeroMeansUnlimited`
- `TestQueueDepth_semaphoreReleasedOnTimeout`

---

## F8: Robustness Integration Tests

Tests with unhealthy upstreams validating graceful degradation.

**Scenarios:**
- Stuck upstream + queue depth → new requests rejected immediately
- Queue drains on completion → subsequent requests succeed
- Mid-stream disconnect → error envelope returned, server continues
- Tool timeout → semaphore slot released (no leak)

**Files:**
- `internal/server/degradation_test.go`

---

## F9: CLI Integration Tests

Execute minimcp binary as subprocess. Build-tagged `//go:build integration`.

**Files:**
- `cmd/minimcp/integration_test.go`

**Test cases:** ls/add/rm/init/bench/test/status/unknown command/bad config.

**Run with:** `go test -tags integration ./cmd/minimcp/ -MINIMCP_BIN=/path/to/minimcp`

---

## Dependencies

```
F1 ──┐
F2 ──┼──► F3 ──► F4
     │
     └── (fixtures validate F1 projections)

F5 ── independent
F6 ── independent (follows runStatus pattern)
F7 ──► F8
F4, F5, F6 ──► F9
```

## Build order

1. F1 + F2 (data files, unblock F3)
2. F3 (bench engine)
3. F6 (minimcp test — quick win)
4. F5 (minimcp init)
5. F4 (minimcp bench CLI)
6. F7 (queue depth)
7. F8 (robustness tests)
8. F9 (CLI integration tests)
