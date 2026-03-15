package registry

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/transport"
)

type Registry struct {
	mu       sync.RWMutex
	tools    map[string]*ToolEntry // open + protected tools
	hidden   map[string]*ToolEntry // hidden tools (excluded from Lookup)
	byServer map[string][]*ToolEntry
}

func New() *Registry {
	return &Registry{
		tools:    make(map[string]*ToolEntry),
		hidden:   make(map[string]*ToolEntry),
		byServer: make(map[string][]*ToolEntry),
	}
}

func (r *Registry) AddServer(serverName string, defs []transport.ToolDefinition, perm *config.PermissionsConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, d := range defs {
		if !config.ValidToolName.MatchString(d.Name) {
			continue
		}
		full := serverName + "." + d.Name
		entry := &ToolEntry{
			Server:        serverName,
			Name:          d.Name,
			FullName:      full,
			FullNameLower: strings.ToLower(full),
			Description:   d.Description,
			DescLower:     strings.ToLower(d.Description),
			InputSchema:   d.InputSchema,
			Permission:    resolvePermission(d.Name, perm),
		}
		if entry.Permission == config.PermHidden {
			r.hidden[entry.FullName] = entry
			continue
		}
		r.tools[entry.FullName] = entry
		r.byServer[serverName] = append(r.byServer[serverName], entry)
	}
}

// AddAction registers a virtual tool. It uses the target tool's permission
// unless overridden by ac.Permission. If the target tool isn't in the registry
// yet, the action is registered with PermOpen as a fallback.
func (r *Registry) AddAction(ac config.ActionConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()

	perm := config.PermOpen
	if ac.Permission != "" {
		perm = config.PermissionLevel(ac.Permission)
	} else {
		targetKey := ac.Server + "." + ac.Tool
		if target, ok := r.tools[targetKey]; ok {
			perm = target.Permission
		}
	}

	full := ac.Server + "." + ac.Name
	entry := &ToolEntry{
		Server:        ac.Server,
		Name:          ac.Name,
		FullName:      full,
		FullNameLower: strings.ToLower(full),
		Description:   ac.Description,
		DescLower:     strings.ToLower(ac.Description),
		Permission:    perm,
		TargetServer:  ac.Server,
		TargetTool:    ac.Tool,
		DefaultArgs:   ac.DefaultArgs,
	}
	r.tools[entry.FullName] = entry
	r.byServer[ac.Server] = append(r.byServer[ac.Server], entry)
}

func (r *Registry) RemoveServer(serverName string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, e := range r.byServer[serverName] {
		delete(r.tools, e.FullName)
	}
	for key, e := range r.hidden {
		if e.Server == serverName {
			delete(r.hidden, key)
		}
	}
	delete(r.byServer, serverName)
}

func (r *Registry) Lookup(fullName string) (*ToolEntry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	e, ok := r.tools[fullName]
	if !ok {
		return nil, fmt.Errorf("tool not found: %s", fullName)
	}
	return e, nil
}

func (r *Registry) All() []CompactEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]CompactEntry, 0, len(r.tools))
	for _, e := range r.tools {
		out = append(out, e.Compact())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AllWithHidden returns all tools including hidden ones (marked with permission="hidden").
func (r *Registry) AllWithHidden() []CompactEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]CompactEntry, 0, len(r.tools)+len(r.hidden))
	for _, e := range r.tools {
		out = append(out, e.Compact())
	}
	for _, e := range r.hidden {
		out = append(out, e.Compact())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Search(query string) []CompactEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	q := strings.ToLower(query)
	var out []CompactEntry
	for _, e := range r.tools {
		if strings.Contains(e.FullNameLower, q) || strings.Contains(e.DescLower, q) {
			out = append(out, e.Compact())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) ServerNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.byServer))
	for name := range r.byServer {
		names = append(names, name)
	}
	return names
}

func (r *Registry) ToolCount(serverName string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byServer[serverName])
}

func resolvePermission(toolName string, perm *config.PermissionsConfig) config.PermissionLevel {
	if perm == nil {
		return config.PermOpen
	}
	for _, h := range perm.Hidden {
		if strings.EqualFold(h, toolName) {
			return config.PermHidden
		}
	}
	for _, p := range perm.Protected {
		if strings.EqualFold(p, toolName) {
			return config.PermProtected
		}
	}
	switch perm.Default {
	case string(config.PermProtected):
		return config.PermProtected
	case string(config.PermHidden):
		return config.PermHidden
	}
	return config.PermOpen
}
