package server

import "encoding/json"

// proxyToolSchemas returns the 4 tools minimcp exposes to agents.
func proxyToolSchemas() []map[string]any {
	return []map[string]any{
		discoverSchema(),
		executeSchema(),
		executeProtectedSchema(),
		configureSchema(),
	}
}

func discoverSchema() map[string]any {
	return map[string]any{
		"name":        "discover",
		"description": "List or search tools across all connected MCP servers. With no params: compact index. With query: keyword search with schemas. With tool+detail: full schema for one tool.",
		"inputSchema": schema(map[string]any{
			"query":  prop("string", "Keyword search query"),
			"tool":   prop("string", "Full tool name (server.tool) for detail lookup"),
			"detail": prop("boolean", "Return full schema for the specified tool"),
		}),
	}
}

func executeSchema() map[string]any {
	return map[string]any{
		"name":        "execute",
		"description": "Execute a tool on an upstream MCP server. Use for open-permission tools. Protected tools must use execute_protected.",
		"inputSchema": schema(map[string]any{
			"server": prop("string", "Server name"),
			"tool":   prop("string", "Tool name (without server prefix)"),
			"params": map[string]any{"type": "object", "description": "Tool arguments"},
		}),
	}
}

func executeProtectedSchema() map[string]any {
	return map[string]any{
		"name":        "execute_protected",
		"description": "Execute a protected tool. Pauses for human approval before forwarding to upstream.",
		"inputSchema": schema(map[string]any{
			"server": prop("string", "Server name"),
			"tool":   prop("string", "Tool name"),
			"params": map[string]any{"type": "object", "description": "Tool arguments"},
		}),
	}
}

func configureSchema() map[string]any {
	return map[string]any{
		"name": "configure",
		"description": "Runtime admin for minimcp. Actions: " +
			"status (server health + response store stats); " +
			"set_projection (tune response fields for a tool — live + persisted, or session_only:true for temporary); " +
			"reload (re-read projection files from disk without restart); " +
			"add_server (connect a new upstream MCP mid-session, persisted to disk); " +
			"remove_server (disconnect upstream). " +
			"Use set_projection to reduce noise when tool responses are too large.",
		"inputSchema": schema(map[string]any{
			"action":       prop("string", "status | set_projection | reload | add_server | remove_server"),
			"server":       prop("string", "Server name (for set_projection, add_server, remove_server)"),
			"tool":         prop("string", "Tool name (for set_projection)"),
			"projection":   map[string]any{"type": "object", "description": "ProjectionConfig: {mode, include, exclude_always, string_limits, array_limits, strip_content}"},
			"session_only": prop("boolean", "If true, projection applies only to this session (not persisted). Default: false."),
			"config":       map[string]any{"type": "object", "description": "ServerConfig for add_server"},
		}),
	}
}

func schema(properties map[string]any) json.RawMessage {
	s := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	b, _ := json.Marshal(s)
	return b
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}
