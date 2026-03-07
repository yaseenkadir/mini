# minimcp

A context-optimising MCP proxy. Sits between an AI agent and one or more upstream MCP servers, reducing token consumption by trimming, projecting, and summarising large responses.

## What it does

- **Proxies** multiple MCP servers behind 4 tools: `discover`, `execute`, `execute_protected`, `configure`
- **Slims responses** — large upstream payloads are written to a `.json` file with a navigable `_meta` index (shape, field list, categorical index, pagination cursors) alongside a `.raw.json` full copy
- **Projects fields** — per-tool config to include/exclude fields, limit array sizes, strip HTML/Markdown
- **Enforces permissions** — tools marked `protected` require explicit approval before execution
- **Routes across servers** — agents call one proxy; minimcp dispatches to the right upstream

## Architecture

```
agent
  └── minimcp (MCP server, stdio)
        ├── discover      → search tools across all upstreams
        ├── execute       → call open-permission tools
        ├── execute_protected → call protected tools (requires approval)
        └── configure     → runtime config: projections, server health, add/remove servers
              ├── github MCP  (HTTP/SSE)
              ├── filesystem MCP (stdio)
              └── ...
```

## Getting started

**Prerequisites:** Go 1.22+, `npx` (for stdio-based MCP servers)

```bash
go build -o minimcp ./cmd/minimcp
```

**Config directory** (default `~/.minimcp`):

```
~/.minimcp/
  config.yaml          # global settings
  servers/
    github.yaml        # one file per upstream server
    filesystem.yaml
  projections/
    github.yaml        # per-server response projections
  responses/           # auto-managed response file cache
```

See `configs/example/` for annotated examples.

**Run:**

```bash
minimcp --config ~/.minimcp
```

Add minimcp as an MCP server in your agent config (e.g. Claude Desktop):

```json
{
  "mcpServers": {
    "minimcp": {
      "command": "/path/to/minimcp",
      "args": ["--config", "/path/to/.minimcp"]
    }
  }
}
```

## Response files

When an upstream response exceeds the inline threshold (default 500 tokens), minimcp writes two files:

| File | Contents |
|------|----------|
| `YYYYMMDDHHMMSSMMM.json` | Slim summary — `_meta` index + projected fields |
| `YYYYMMDDHHMMSSMMM.raw.json` | Full upstream response, pretty-printed |

The slim file's `_meta.raw` field points to the raw file so agents can drill in without a second MCP call.

## Projection config

```yaml
# ~/.minimcp/projections/github.yaml
list_pull_requests:
  mode: slim          # strip noise fields, flatten 1 level, build index
  array_limits:
    default: 20
  string_limits:
    body: 200

get_file_contents:
  strip_content: true
  string_limits:
    content: 500
```

## Permissions

```yaml
# ~/.minimcp/servers/github.yaml
permissions:
  default: open
  protected:
    - create_pull_request
    - merge_pull_request
    - push_files
  hidden:
    - internal_tool
```

`execute` refuses protected tools. `execute_protected` prompts for approval before calling them.

## Development

```bash
go test ./...
go build ./...
```

## License

MIT
