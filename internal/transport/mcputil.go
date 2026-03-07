package transport

// normalizeID converts JSON-decoded float64 IDs to int64.
// The JSON decoder unmarshals numbers into interface{} as float64,
// but RPC IDs are integers — callers compare them as int64.
func normalizeID(id any) any {
	if f, ok := id.(float64); ok {
		return int64(f)
	}
	return id
}

// toToolDefs converts the wire MCPTool format to the internal ToolDefinition type.
func toToolDefs(tools []MCPTool) []ToolDefinition {
	defs := make([]ToolDefinition, len(tools))
	for i, t := range tools {
		defs[i] = ToolDefinition{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema}
	}
	return defs
}
