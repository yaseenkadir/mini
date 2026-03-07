# CLAUDE.md

This file provides guidance to Claude Code when working with code in this repository.

## Commands

```bash
export PATH="/opt/homebrew/bin:$PATH"   # Go 1.26.1 lives here

go build ./...
go test ./...

# Run a single test
go test ./internal/server/... -run TestExecuteRoutesToUpstream -v

# Build the binary
go build -o minimcp ./cmd/minimcp
```

## Philosophy

minimcp has two goals, in order:

1. **Reduce token overhead from MCP responses** — upstream tool responses are often enormous; agents pay for every token in both input and output processing
2. **Allow agents to be more autonomous** — fewer interruptions, better signal-to-noise, agents can act confidently on trimmed responses rather than drowning in irrelevant data

Every feature decision should serve one of these two goals.

## Code style

### Size limits

- Functions: aim for ≤ 15 lines; anything > 25 lines must be broken into smaller functions
- Files: aim for ≤ 300 lines; > 450 lines warrants a refactor; > 500 lines is a critical priority

### Principles (in priority order)

1. **Correctness** — behaviour must be right first
2. **Maintainability / Readability / Testability** — explicit, easy-to-reason-about code; self-documenting names
3. **Simplicity** — leverage stdlib, reuse existing code, refactor often; no unnecessary abstractions
4. **Performance** — avoid obvious inefficiencies, but not at the cost of the above

### Comments

Comments exist for one reason only: to explain *why* a non-obvious behaviour is necessary, when that reason cannot be expressed through better naming. Do not use comments to:
- Describe what the code is doing (rename the function/variable instead)
- Act as section dividers or structural markers
- Repeat information already in the function name or type

If you feel the urge to add a comment that describes *what*, improve the name. If you feel the urge to add a section divider comment, split the code into smaller functions or files instead.

### Testing

- Cover happy paths, argument permutations, error cases, and edge cases
- Prefer fakes over mocks (`transport.FakeConnection` is the established pattern)
- If something is hard to test, the abstraction is probably wrong — fix the design, not the test
- Tests are the safety net for refactoring; they must be rock solid

**Test structure — no comment separators:**

Do not use `// --- section ---` style comment dividers in test files. They are brittle and go stale.

Instead:
- Use `t.Run("descriptive name", func(t *testing.T) {...})` to group related cases within one function
- Use separate test files per component (`pending_test.go`, `prefix_writer_test.go`) — the filename is the grouping
- Use table-driven tests with a `name` field for permutation coverage
- Write test function names descriptively enough that no separator is needed

## Architecture

minimcp is a context-optimising MCP proxy. Agents talk to it via stdio; it routes calls to one or more upstream MCP servers (stdio or HTTP/SSE).

**4 tools exposed to agents:** `list` (discover), `exec` (execute), `exec_protected` (execute protected), `configure`

**Request flow:**

```
agent → Serve() → session handler → handleDiscover / handleExecute / handleExecuteProtected / handleConfigure
                                         ↓
                                   registry.Lookup()   — resolves server+tool, checks permission
                                         ↓
                                   upstream.callTool()  — dispatches to upstream connection
                                         ↓
                                   projection.Apply()   — trim/strip/limit the response
                                         ↓
                                   response.Builder.Build() — inline or write to file
```

### Key packages

| Package | Role |
|---|---|
| `internal/transport` | `Connection` interface; `StdioConnection` (subprocess), `HTTPConnection` (SSE/streamable), `FakeConnection` (tests); `pendingMap` (in-flight request tracking) |
| `internal/config` | `Config`, `ServerConfig`, `ProjectionConfig`, `ActionConfig` types + YAML loader; `ValidServerName` regex |
| `internal/registry` | Tool index keyed by `"server.tool"`; permission resolution; action (virtual tool) support |
| `internal/server` | `Server` struct + `Serve()` loop + handlers; `Session` (per-connection projection overrides) |
| `internal/projection` | `Apply(value, cfg, defaults)` → `Result{Summary, ElidedKeys, Passthrough}`; HTML/MD stripping |
| `internal/response` | `Builder`/`Store`; inline vs. file threshold; TTL-based file lifecycle |
| `internal/auth` | API key + OAuth2 PKCE token storage |

### Response envelope

Every `exec`/`exec_protected` call returns:
```json
{
  "server", "tool", "ok", "summary",
  "response_meta", "elided_keys", "passthrough",
  "inline": true/false
}
```
- Responses < `inline_threshold` tokens: `inline=true`, no file written
- Larger responses: written to `~/.minimcp/responses/<timestamp>.json` (slim) and `<timestamp>.raw.json` (full)

### Config directory layout

```
~/.minimcp/
  config.yaml              # global Config
  servers/<name>.yaml      # one ServerConfig per upstream
  projections/<name>.yaml  # ProjectionConfig map (tool → config)
  actions/<name>.yaml      # ActionConfig (virtual tools with pre-filled args)
  responses/               # auto-managed response store
  tokens/                  # OAuth token cache
```

Projections can be embedded inline in a server's YAML under `projections:`. A `"*"` key is a wildcard applying to all tools on that server.

### Permissions

Three tiers: `open` (default), `protected` (requires `exec_protected`), `hidden` (invisible to `list`). Defined per-server in `permissions.protected`, `permissions.hidden`, `permissions.default`.

### Security defaults

- Server names validated against `^[a-zA-Z0-9_-]+$` at all input boundaries (CLI, MCP protocol, config load)
- Runtime `add_server` via MCP only allows HTTP transports; stdio opt-in via `dangerous_allow_runtime_stdio: true`
- HTTP upstreams block redirects (session token exfiltration prevention)
- Response bodies capped at 64MB; error bodies at 4KB

### Testing pattern

```go
fake := fakeConn("toolA", "toolB")
fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)
srv.AddConnection(ctx, config.ServerConfig{Name: "myserver"}, fake)

resp := serve(t, srv, callTool("exec", map[string]any{...}))
text := toolResultText(t, resp)
```

`serve()` in `server_test.go` automatically prepends the `initialize` handshake. For transport-level tests, `makePipeConn()` in `stdio_test.go` creates a pipe-backed `StdioConnection` without spawning a subprocess.

### CLI subcommands

`minimcp [--config DIR] <command>`: `serve` (default), `ls`, `add`, `rm`, `status`, `cleanup`, `auth`
