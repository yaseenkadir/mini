# minimcp Roadmap

## What is minimcp (v0.1)

minimcp is an MCP proxy that sits between AI agents (Claude, Cursor, etc.) and upstream MCP servers. Instead of agents connecting directly to every tool server, they connect to minimcp once and get a unified, controlled interface.

### Capabilities in v0.1

**Core proxy**
- Routes tool calls across multiple upstream MCP servers (`server.tool` namespacing)
- Supports both stdio subprocesses and HTTP/SSE/streamable upstreams
- Runtime server registration and removal (HTTP transports by default; stdio opt-in)

**Context optimisation**
- Response projection: trim large responses by field inclusion/exclusion, array limits, string limits, depth limits
- Content stripping: HTML and Markdown stripped from large text fields automatically
- Response file store: large responses written to `~/.minimcp/responses/` with configurable TTL and disk budget, returning a file path agents can `cat`/`jq` instead of receiving walls of text inline
- Per-tool and server-wide default projection configs

**Access control**
- Three permission tiers per tool: `open`, `protected` (requires `exec_protected`), `hidden`
- Per-server permission configs with default tier support

**Auth**
- API key and Bearer token injection (static or `${ENV_VAR}` references)
- OAuth2 PKCE flow with token persistence

**Reliability**
- Retry with exponential backoff on HTTP 429/503, respecting `Retry-After` headers (up to 3 attempts)
- Configurable per-tool timeouts and HTTP client timeouts
- Automatic upstream reconnection with backoff on stdio connection failure

**Developer tooling**
- `minimcp add` / `minimcp rm` for managing server configs
- `minimcp auth <server>` for OAuth flows
- `--from-claude` import from Claude Desktop and Claude Code config files
- `--from-cursor` import from Cursor `mcp.json`
- `--from-codex` import from Codex `config.toml` (TOML format)
- `--from-gemini` import from Gemini CLI `settings.json`
- `configure` tool for runtime introspection and control
- `minimcp bench` — token reduction benchmarks across projection modes
- `minimcp test` — CI-safe health check (connects to each upstream, exits 1 on failure)
- `minimcp init` — interactive setup wizard

**HTTP mode and daemon**
- `minimcp serve --http :4857` to also accept HTTP/SSE connections alongside stdio
- `minimcp daemon` — shared background daemon; multiple agents connect via HTTP without spawning new subprocesses
- stdio `serve` auto-detects a running daemon and proxies through it (transparent to agents)

**Observability**
- Per-call: `estimated_raw_tokens`, `estimated_tokens_saved`, `latency_ms` in every exec response envelope
- Per-session: call count, error count, total latency, estimated tokens saved (via `configure status`)
- Per-upstream: same stats surfaced in status report
- All token counts clearly labeled as estimates

**Security**
- Server name validation at all input boundaries (prevents path traversal)
- SSRF blocking on all upstream URLs: private IPs, loopback, `.local`/`.internal` TLDs, link-local ranges
- Redirect blocking on HTTP upstreams (session token exfiltration prevention)
- Response body size caps (64MB normal, 4KB error bodies); request body cap at 1MB
- `dangerous_allow_runtime_stdio` flag (off by default) gates runtime subprocess execution
- `add_server` strips `auth` and `headers` to prevent prompt-injection credential exfiltration
- See SECURITY.md for full threat model and mitigation details

---

## Roadmap

Priority is impact on developer workflows — making agents faster, cheaper, safer, and more capable.

---

### v0.2 — Observability & Developer Experience

**`/metrics` endpoint on the daemon**
- Expose per-tool call counts, error rates, and latency histograms as JSON at `GET /metrics`
- Builds on per-session and per-upstream counters already tracked in v0.1
- Format: human-readable JSON by default; optional `?format=prometheus` for Prometheus text format
- *Code changes*: HTTP handler on daemon's existing port; no new dependencies for JSON mode

**Hot reload**
- `SIGHUP` or `configure reload` reloads server configs without dropping existing connections
- Adds/removes servers that changed; existing connections untouched
- *Code changes*: `server.Reload(newCfg)` that diffs old/new server lists and calls `AddUpstream`/`RemoveServer`

**Request/response logging**
- Optional structured log of every tool call: server, tool, params hash, duration, response size
- Configurable log level and output (file, stderr, syslog)
- *Code changes*: add call logging in `callUpstream`; log file rotation via `lumberjack`

**CI setup**
- GitHub Actions: `go build`, `go test`, `go vet`, `staticcheck` on every PR
- Race detector run (`-race`) on test suite
- Coverage report posted to PR as comment
- *Code changes*: `.github/workflows/ci.yml`; add `//go:build ignore` guards on integration tests requiring `npx`

---

### v0.3 — Response Caching

Agents frequently call the same read-only tools with identical parameters (fetching the same GitHub issue, the same file listing). Every call burns tokens and latency.

**Deterministic caching**
- Cache key: `hash(server + tool + canonicalJSON(params))`
- Configurable TTL per tool (e.g. `cache_ttl: 5m`) and global default
- Cache stored in the existing response store (reuse TTL/eviction infrastructure)
- Tools marked `no_cache: true` in projection config bypass it
- *Code changes*: `internal/cache` package wrapping the response store; check in `callUpstream` before upstream call; cache writes on success

**Cache invalidation**
- `configure` action `invalidate_cache` clears by server, tool, or all
- Write-through invalidation: calling a mutating tool (configurable list) clears related cache entries
- *Code changes*: tag entries with server+tool in store; `Store.InvalidateByTag(tag)`

**Impact**: Read-heavy workloads (code review agents, documentation agents) could see 50-80% reduction in upstream calls.

---

### v0.4 — Request & Response Pipeline

Agents send whatever the tool schema asks for. But often you want to rewrite inputs or outputs systematically — add a default repo, strip a wrapper object, rename a field the agent keeps getting wrong.

**Input transformation**
- Per-tool `transform_input` config: add/rename/remove params before forwarding
- Template values: `${session.user}`, `${env.MY_VAR}`, literal overrides
- *Code changes*: `internal/transform` package; apply in `callUpstream` before `conn.Call`

**Output transformation**
- Per-tool `transform_output` config: rename fields, wrap/unwrap, inject static fields
- Complements projection (projection trims, transform restructures)
- *Code changes*: apply in `buildEnvelope` after projection

**Conditional tool visibility**
- `visible_if` config: tool only appears in `list` if a condition is met (e.g. `${env.FEATURE_FLAG} == "true"`)
- *Code changes*: filter in `registry.All()` / `registry.Search()` based on session/env context

**Tool chaining (actions v2)**
- Action can call multiple tools in sequence, passing outputs between them
- Simple pipeline DSL in YAML: `steps: [{tool: X, output_as: result}, {tool: Y, params: {id: "${result.id}"}}]`
- *Code changes*: `internal/pipeline` package; `ActionConfig` grows `Steps []PipelineStep`; new `executePipeline` in handlers

---

### v0.5 — Multi-Agent & Session Isolation

v0.1 has one shared session per MCP connection. As teams use minimcp with multiple agents simultaneously, they need isolation.

**HTTP listen mode**
- minimcp listens on a port; multiple agents connect via HTTP/SSE
- Each connection gets an isolated session with its own projections and identity
- *Code changes*: `internal/server/http_server.go`; session keyed by connection, not global; `config.yaml` `listen_mode: http`

**Per-session rate limits**
- Max calls/minute per session, per tool, per upstream server
- Returns a structured error with retry guidance when exceeded
- *Code changes*: `internal/ratelimit` package (token bucket); checked in `callUpstream`

**Named sessions**
- Sessions can declare identity (`X-Session-Id` header or stdio init params)
- Projections and permissions can be scoped to session identities
- *Code changes*: `Session` struct grows `ID string`; projection lookup checks session identity

---

### v0.6 — Audit & Cost Tracking

Once agents run autonomously, you need to know what they did and what it cost.

**Audit log**
- Append-only JSONL log: timestamp, session, server, tool, param fingerprint, response size, duration, ok/error
- Never logs param values by default (only hashes); opt-in param logging with redaction rules
- *Code changes*: `internal/audit` package; write in `callUpstream`; rotate via size/time

**Cost estimation**
- Token count per call (input params + response) estimated using the existing `EstimateTokens`
- Running totals per session and per tool, surfaced in `configure status`
- Budget limits: `max_tokens_per_session: 100000` rejects calls when exceeded
- *Code changes*: accumulate in `Session`; check budget gate in `callUpstream`

**PII redaction**
- Configurable regex/field-name rules that scrub values before audit logging and response storage
- Built-in rules for common patterns (API keys, emails, credit card numbers)
- *Code changes*: `internal/redact` package; applied to audit log writes and optionally to response files

---

### v0.7 — Reliability & Failover

**Fallback servers**
- `fallback: secondary-github` in server config; if primary returns 5xx or times out, retry on fallback
- Transparent to the agent
- *Code changes*: `ServerConfig.Fallback string`; `callUpstream` retries on fallback server on connection error

**Circuit breaker**
- After N consecutive failures, open the circuit for a cooldown period (no requests sent)
- Half-open state probes with one request; closes on success
- *Code changes*: `internal/breaker` package; wraps `upstream.callTool`

**Upstream health checks**
- Periodic background `Health()` calls to detect dead upstreams before agents try to use them
- `configure status` shows last health check result and latency
- *Code changes*: ticker in `upstreamServer`; store last health result; expose in `stats()`

**Connection pooling for HTTP upstreams**
- Reuse HTTP connections across calls (already done by Go's `http.Transport`, but make it explicit and configurable)
- Max idle connections, keep-alive timeout configurable per server
- *Code changes*: `NewHTTPConnection` creates a shared `http.Transport` with tunable pool settings

---

### v0.8 — Security Hardening

**Human-in-the-loop approval**
- Protected tools can require a human `yes/no` before execution (currently the `approval` package is internal-only)
- Web UI approval queue: agent call arrives, minimcp holds it, human approves/denies via browser
- *Code changes*: expose `internal/approval` via HTTP endpoint; `exec_protected` blocks on approval channel

**Request signing**
- HMAC-sign outbound HTTP requests with a shared secret; upstreams can verify
- *Code changes*: `ServerConfig.SigningKey`; `doPost` adds `X-Minimcp-Signature` header

**Secret scanning**
- Warn (log + optional block) when tool params contain strings matching secret patterns
- Prevents agents from accidentally forwarding secrets they've read to external APIs
- *Code changes*: `internal/secrets` package; scan params in `callUpstream` before forwarding

**mTLS for upstream HTTP**
- `ServerConfig` supports `tls_cert` / `tls_key` / `tls_ca` for mutual TLS to upstreams
- *Code changes*: `NewHTTPConnection` builds custom `tls.Config` from cert paths

---

### v0.9 — Ecosystem & Distribution

**Package distribution**
- Homebrew formula (`brew install minimcp`)
- `apt`/`yum` packages via goreleaser
- Docker image (`ghcr.io/minimcp/minimcp`)
- *Code changes*: `.goreleaser.yml`; Dockerfile; package scripts

**Plugin system**
- Go plugin or subprocess-based extensions that can add custom auth providers, transform functions, or approval handlers
- *Code changes*: `internal/plugin` package with defined interface; load from `~/.minimcp/plugins/`

**MCP registry integration**
- `minimcp search <query>` searches a public registry of MCP servers
- `minimcp install <server>` fetches config and adds it
- *Code changes*: `cmd/minimcp/search.go`; registry client against a hosted API or community repo

**Import from more sources** *(Cursor, Codex, Gemini CLI done; remaining: Windsurf, Zed, Continue)*
- Windsurf, Zed, Continue config file formats
- *Code changes*: extend existing `--from-*` flags pattern in `cmd/minimcp/add.go`

---

### v1.0 — Production Ready

- Stable config format with documented backwards-compatibility guarantees
- Comprehensive user documentation (hosted docs site)
- Security audit by a third party
- Performance benchmarks (calls/sec, p99 latency, memory at scale)
- `minimcp validate` command that checks config for common mistakes
- Integration test suite against real public MCP servers (GitHub, filesystem) run in CI

**Internationalisation (i18n)**
- User-facing strings (error messages, list output, CLI help) extracted to locale files
- `MINIMCP_LANG` env var or `language: en` config key selects locale; falls back to `en`
- Embedded locale files via `embed.FS` — no external dependency
- At minimum: English (baseline), Japanese, and Simplified Chinese locale files
- CI validates locale files are complete against the English baseline
- *Code changes*: `internal/i18n` package; `T(key, args...)` helper used throughout; `cmd/minimcp/locales/` directory

---

## CI Story

**Immediate (add now)**

```yaml
# .github/workflows/ci.yml
on: [push, pull_request]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: '1.26' }
      - run: go build ./...
      - run: go vet ./...
      - run: go test ./... -race -count=1 -timeout 120s
      - run: go test ./... -coverprofile=coverage.out
      - uses: codecov/codecov-action@v4
```

**Tag integration tests** that require `npx` or network access with `//go:build integration` so the fast CI path skips them. Run integration tests nightly or on release branches.

**Linting**: add `staticcheck` or `golangci-lint` to catch issues the compiler misses (unused exports, shadowed variables, printf format mismatches).

---

## Feature Priority Summary

| Version | Theme | Developer Impact |
|---|---|---|
| v0.2 | Observability + CI | Debug production issues; confidence in changes |
| v0.3 | Caching | Dramatically fewer upstream calls; faster agents |
| v0.4 | Pipeline | Agents need less prompt engineering to use tools correctly |
| v0.5 | Multi-agent | Teams can share one proxy; agents don't interfere |
| v0.6 | Audit + Cost | Know what agents did and what it cost; enforce budgets |
| v0.7 | Reliability | Upstreams go down; agents should degrade gracefully |
| v0.8 | Security | Autonomous agents doing sensitive work need guardrails |
| v0.9 | Ecosystem | Lower barrier to adoption; community growth |
| v1.0 | Production | Enterprise and team adoption |
