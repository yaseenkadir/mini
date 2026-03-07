package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/minimcp/minimcp/internal/config"
)

type stringSlice []string

func (s *stringSlice) String() string  { return strings.Join(*s, ", ") }
func (s *stringSlice) Set(v string) error { *s = append(*s, v); return nil }

func runAdd(configDir string, args []string) {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	url := fs.String("url", "", "HTTP/SSE server URL")
	fromClaude := fs.String("from-claude", "", "import from Claude Desktop MCP config JSON")
	var headers, protected stringSlice
	fs.Var(&headers, "header", "HTTP header as Key=Value (repeatable)")
	fs.Var(&protected, "protected", "tool name to mark protected (repeatable)")
	fs.Parse(args) // pre-parse to catch --from-claude before NAME check

	if *fromClaude != "" {
		importFromClaude(configDir, *fromClaude)
		return
	}

	// NAME must come first; parse flags from what follows it
	if len(args) == 0 {
		fatalf("usage: minimcp add NAME [--url URL | CMD ARGS...] [flags]")
	}
	name := args[0]
	fs.Parse(args[1:])
	rest := fs.Args()

	var sc serverYAML
	sc.Name = name

	if *url != "" {
		sc.Transport = "http"
		sc.URL = *url
		sc.Headers = parseHeaders(headers)
	} else {
		if len(rest) == 0 {
			fatalf("provide --url or a command after NAME")
		}
		sc.Command = rest[0]
		sc.Args = rest[1:]
	}

	if len(protected) > 0 {
		sc.Permissions = &permissionsYAML{Protected: []string(protected)}
	}

	writeServerYAML(configDir, name, sc)
}

func runRemove(configDir string, args []string) {
	if len(args) == 0 {
		fatalf("usage: minimcp rm NAME")
	}
	if !config.ValidServerName.MatchString(args[0]) {
		fatalf("invalid server name %q: must match ^[a-zA-Z0-9_-]+$", args[0])
	}
	path := filepath.Join(configDir, "servers", args[0]+".yaml")
	if err := os.Remove(path); err != nil {
		fatalf("remove %s: %v", path, err)
	}
	fmt.Printf("removed %s\n", args[0])
}

type claudeMCPEntry struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

const maxClaudeConfigBytes = 10 << 20 // 10 MB

func importFromClaude(configDir, path string) {
	info, err := os.Stat(path)
	if err != nil {
		fatalf("stat %s: %v", path, err)
	}
	if info.Size() > maxClaudeConfigBytes {
		fatalf("%s is too large (%d bytes); expected a Claude config file", path, info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fatalf("read %s: %v", path, err)
	}

	servers := extractClaudeMCPServers(data)
	if len(servers) == 0 {
		fmt.Println("no mcpServers found in config")
		return
	}

	for name, entry := range servers {
		writeServerYAML(configDir, name, claudeEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in headers with ${ENV_VAR} references")
}

// extractClaudeMCPServers handles both Claude Desktop (top-level mcpServers)
// and Claude Code (~/.claude.json, projects[path].mcpServers) formats.
func extractClaudeMCPServers(data []byte) map[string]claudeMCPEntry {
	// Try Claude Desktop format first
	var desktop struct {
		McpServers map[string]claudeMCPEntry `json:"mcpServers"`
	}
	if json.Unmarshal(data, &desktop) == nil && len(desktop.McpServers) > 0 {
		return desktop.McpServers
	}

	// Try Claude Code format: projects[path].mcpServers
	var claudeCode struct {
		Projects map[string]struct {
			McpServers map[string]claudeMCPEntry `json:"mcpServers"`
		} `json:"projects"`
	}
	if json.Unmarshal(data, &claudeCode) != nil {
		return nil
	}

	merged := map[string]claudeMCPEntry{}
	for _, proj := range claudeCode.Projects {
		for name, entry := range proj.McpServers {
			if _, exists := merged[name]; !exists {
				merged[name] = entry
			} else {
				fmt.Fprintf(os.Stderr, "warning: duplicate server name %q across projects — keeping first seen\n", name)
			}
		}
	}
	return merged
}

type serverYAML struct {
	Name        string            `yaml:"name"`
	Transport   string            `yaml:"transport,omitempty"`
	URL         string            `yaml:"url,omitempty"`
	Command     string            `yaml:"command,omitempty"`
	Args        []string          `yaml:"args,omitempty"`
	Env         []string          `yaml:"env,omitempty"`
	Headers     map[string]string `yaml:"headers,omitempty"`
	Permissions *permissionsYAML  `yaml:"permissions,omitempty"`
}

type permissionsYAML struct {
	Protected []string `yaml:"protected,omitempty"`
	Hidden    []string `yaml:"hidden,omitempty"`
}

func claudeEntryToServer(name string, entry claudeMCPEntry) serverYAML {
	sc := serverYAML{Name: name}
	if entry.URL != "" || entry.Type == "http" || entry.Type == "sse" {
		sc.Transport = "http"
		sc.URL = entry.URL
		sc.Headers = entry.Headers
	} else {
		sc.Command = entry.Command
		sc.Args = entry.Args
		for k, v := range entry.Env {
			sc.Env = append(sc.Env, k+"="+v)
		}
	}
	return sc
}

func writeServerYAML(configDir, name string, sc serverYAML) {
	if !config.ValidServerName.MatchString(name) {
		fatalf("invalid server name %q: must match ^[a-zA-Z0-9_-]+$", name)
	}
	dir := filepath.Join(configDir, "servers")
	if err := os.MkdirAll(dir, 0700); err != nil {
		fatalf("create servers dir: %v", err)
	}
	path := filepath.Join(dir, name+".yaml")
	data, _ := yaml.Marshal(sc)
	if err := os.WriteFile(path, data, 0600); err != nil {
		fatalf("write %s: %v", path, err)
	}
	fmt.Printf("added %s → %s\n", name, path)
}

func parseHeaders(pairs []string) map[string]string {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}
