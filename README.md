# mini

mini: an MCP proxy with two goals:

1. **Reduce token overhead from MCP responses** — upstream tool responses are often enormous; your agent pays for every token on every turn
2. **Allow agents to act more autonomously** — better signal-to-noise means fewer interruptions, less confusion, and agents that can complete tasks without constant course-correction

## Why MCP responses bloat your context

Modern AI coding agents work in an agentic loop: the model reads the conversation (including all previous tool results), decides the next action, calls a tool, gets the result appended to context, and repeats. Every token in that context is paid for on every subsequent turn — both as input tokens (what the model reads) and, indirectly, as output tokens (the model has more to reason over).

MCP servers are not designed with token budgets in mind. A single `list_pull_requests` call from the GitHub MCP server returns the full JSON for every PR — body, labels, assignees, review requests, links, timestamps — for every item in the list. That might be 20,000+ tokens for a busy repo. A `get_file_contents` call returns the raw file with no size limit. `search_code` returns full file snippets for every match.

Each of these results sits in the context for the rest of the agent's session. In a long coding session with 20-30 tool calls, context pollution from unfiltered MCP responses is typically the dominant cost driver.

For a deeper look at how the agentic loop works:
- [Claude Code: How agents work](https://docs.anthropic.com/en/docs/claude-code/overview)
- [OpenAI: Building effective agents](https://platform.openai.com/docs/guides/agents)

## What mini does

mini sits between your agent and every MCP server. Agents see one proxy with four tools instead of many servers with hundreds of tools.

```
agent
  └── mini (stdio MCP server)
        ├── list           → discover tools across all upstreams
        ├── exec           → call open-permission tools
        ├── exec_protected → call protected tools (requires approval)
        └── configure      → runtime control: projections, server health, add/remove servers
              ├── github MCP     (HTTP/SSE)
              ├── filesystem MCP (stdio)
              └── ...
```

**Token reduction mechanisms:**

- **Response projection** — per-tool config to include/exclude fields, cap array sizes, limit string lengths, set depth limits. A 20,000-token PR list becomes a 400-token summary.
- **Content stripping** — HTML and Markdown automatically stripped from large text fields (PR bodies, file contents, descriptions). Agents rarely benefit from raw markup.
- **Response files** — large responses written to `~/.mini/responses/` with a slim summary returned inline. The agent gets shape + key fields + a file path to drill into if needed, instead of a wall of JSON.
- **Custom actions** — virtual tools with pre-filled arguments so agents make fewer, more targeted calls instead of fetching everything and filtering locally.
- **Permission tiers** — hide irrelevant or dangerous tools entirely, reducing `list` output and eliminating tools the agent might call unnecessarily.

## Getting started

**Prerequisites:** Go 1.26.1+

```bash
go build -o mini ./cmd/mini
```

**Add a server:**

```bash
# HTTP/SSE upstream
mini add github --url https://api.githubcopilot.com/mcp/

# Stdio subprocess
mini add filesystem npx -y @modelcontextprotocol/server-filesystem /path/to/project
```

**Config directory** (default `~/.mini`):

```
~/.mini/
  config.yaml          # global settings
  servers/
    github.yaml        # one file per upstream
    filesystem.yaml
  projections/
    github.yaml        # per-server response projections
  responses/           # auto-managed response file store
```

**Wire it into your agent** (Claude Desktop example):

```json
{
  "mcpServers": {
    "mini": {
      "command": "/path/to/mini",
      "args": ["--config", "/path/to/.mini"]
    }
  }
}
```

**Import from existing config:**

```bash
mini add --from-claude ~/.claude.json                  # Claude Code
mini add --from-claude ~/Library/Application\ Support/Claude/claude_desktop_config.json  # Claude Desktop
mini add --from-cursor ~/.cursor/mcp.json              # Cursor
mini add --from-codex ~/.codex/config.toml             # OpenAI Codex CLI
mini add --from-gemini ~/.config/gemini/settings.json  # Gemini CLI
mini add --from-openclaw ~/.openclaw/openclaw.json     # OpenClaw (MoltBot)
```

## Daemon mode

Run mini as a shared background daemon so multiple agents can connect without each spawning their own subprocess:

```bash
mini daemon          # start the daemon (binds to 127.0.0.1, random port)
mini daemon status   # show port + active sessions
```

When a daemon is running, `mini serve` (the stdio entry point) auto-detects it and proxies through it transparently — agents don't need to know or care.

You can also expose an HTTP/MCP endpoint directly:

```bash
mini serve --http :4857   # stdio + HTTP on :4857
```

The daemon port is stored in `~/.mini/daemon.port` and the HTTP endpoint is always localhost-only.

## Response projection

```yaml
# ~/.mini/projections/github.yaml
list_pull_requests:
  include: [number, title, state, user, created_at, draft]
  array_limits:
    default: 20
  string_limits:
    body: 300

get_file_contents:
  strip_content: true
  string_limits:
    content: 2000

"*":                  # wildcard — applies to all tools on this server
  depth_limit: 3
  auto_strip_threshold: 500
```

## Permissions

```yaml
# ~/.mini/servers/github.yaml
permissions:
  default: open
  protected:
    - create_pull_request
    - merge_pull_request
    - push_files
  hidden:
    - internal_tool
```

`exec` refuses protected tools. `exec_protected` calls them (with optional human approval). Hidden tools are invisible to `list`.

## Authentication

```yaml
# ~/.mini/servers/github.yaml
auth:
  type: bearer
  token: ${GITHUB_TOKEN}   # env var expansion

# OAuth2 PKCE
auth:
  type: oauth2
  client_id: ...
  auth_url: https://...
  token_url: https://...
  scopes: [repo, read:user]
```

```bash
mini auth github   # opens browser, stores token
```

## Security defaults

- Runtime `add_server` via MCP only allows HTTP upstreams by default. Set `dangerous_allow_runtime_stdio: true` to allow subprocess execution at runtime.
- Server names validated against `^[a-zA-Z0-9_-]+$` everywhere they appear in file paths.
- HTTP upstreams block redirects to prevent session token exfiltration.
- Response bodies capped at 64MB.

## Development

```bash
export PATH="/opt/homebrew/bin:$PATH"
go test ./...
go build ./...
```

See [ROADMAP.md](ROADMAP.md) for what's coming next.

## License

MIT
