package registry

import (
	"encoding/json"

	"github.com/minimcp/minimcp/internal/config"
)

type ToolEntry struct {
	Server        string
	Name          string
	FullName      string // "server.tool"
	FullNameLower string // pre-lowercased for search
	Description   string
	DescLower     string // pre-lowercased for search
	InputSchema   json.RawMessage
	Permission    config.PermissionLevel

	// Virtual-tool fields (set only for actions).
	TargetServer string         // real server to call
	TargetTool   string         // real tool name to call
	DefaultArgs  map[string]any // pre-baked args; call-time args win on conflict
}

// CompactEntry is what discover returns per tool — no full schema.
type CompactEntry struct {
	Name        string                 `json:"name"`
	Server      string                 `json:"server"`
	Description string                 `json:"description"`
	Permission  config.PermissionLevel `json:"permission"`
}

func (e *ToolEntry) Compact() CompactEntry {
	return CompactEntry{
		Name:        e.FullName,
		Server:      e.Server,
		Description: e.Description,
		Permission:  e.Permission,
	}
}
