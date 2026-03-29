package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"

	"github.com/mcpmini/mini/internal/config"
)

type stringSlice []string

func (s *stringSlice) String() string  { return strings.Join(*s, ", ") }
func (s *stringSlice) Set(v string) error { *s = append(*s, v); return nil }

func runAdd(configDir string, args []string) {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	url := fs.String("url", "", "HTTP/SSE server URL")
	fromClaude := fs.String("from-claude", "", "import from Claude Desktop / Claude Code config JSON")
	fromCursor := fs.String("from-cursor", "", "import from Cursor mcp.json config")
	fromCodex := fs.String("from-codex", "", "import from Codex config.toml")
	fromGemini := fs.String("from-gemini", "", "import from Gemini CLI settings.json")
	fromOpenClaw := fs.String("from-openclaw", "", "import from OpenClaw (MoltBot) openclaw.json config")
	var headers, protected stringSlice
	fs.Var(&headers, "header", "HTTP header as Key=Value (repeatable)")
	fs.Var(&protected, "protected", "tool name to mark protected (repeatable)")
	fs.Parse(args) //nolint:errcheck

	switch {
	case *fromClaude != "":
		importFromClaude(configDir, *fromClaude)
		return
	case *fromCursor != "":
		importFromCursor(configDir, *fromCursor)
		return
	case *fromCodex != "":
		importFromCodex(configDir, *fromCodex)
		return
	case *fromGemini != "":
		importFromGemini(configDir, *fromGemini)
		return
	case *fromOpenClaw != "":
		importFromOpenClaw(configDir, *fromOpenClaw)
		return
	}

	// NAME must come first; parse flags from what follows it
	if len(args) == 0 {
		fatalf("usage: mini add NAME [--url URL | CMD ARGS...] [flags]")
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
		fatalf("usage: mini rm NAME")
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
	servers := extractClaudeMCPServers(readConfigFile(path))
	if len(servers) == 0 {
		fmt.Println("no mcpServers found in config")
		return
	}
	for name, entry := range servers {
		writeServerYAML(configDir, name, claudeEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in headers with ${ENV_VAR} references")
}

// importFromCursor reads a Cursor mcp.json which uses the same mcpServers
// JSON format as Claude Desktop.
func importFromCursor(configDir, path string) {
	data := readConfigFile(path)
	servers := extractClaudeMCPServers(data) // identical format
	if len(servers) == 0 {
		fmt.Println("no mcpServers found in Cursor config")
		return
	}
	for name, entry := range servers {
		writeServerYAML(configDir, name, claudeEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in headers with ${ENV_VAR} references")
}

// importFromCodex reads a Codex config.toml.
// Format: [mcp_servers.NAME] sections with command/args/env or url fields.
func importFromCodex(configDir, path string) {
	data := readConfigFile(path)
	var cfg struct {
		McpServers map[string]codexMCPEntry `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		fatalf("parse %s: %v", path, err)
	}
	if len(cfg.McpServers) == 0 {
		fmt.Println("no mcp_servers found in Codex config")
		return
	}
	for name, entry := range cfg.McpServers {
		writeServerYAML(configDir, name, codexEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in env with ${ENV_VAR} references")
}

type codexMCPEntry struct {
	Command   string            `toml:"command"`
	Args      []string          `toml:"args"`
	Env       map[string]string `toml:"env"`
	Transport string            `toml:"transport"`
	URL       string            `toml:"url"`
	Headers   map[string]string `toml:"headers"`
}

func codexEntryToServer(name string, entry codexMCPEntry) serverYAML {
	sc := serverYAML{Name: name}
	if entry.URL != "" || entry.Transport == "http" {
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

// importFromGemini reads a Gemini CLI settings.json.
// Format: mcpServers map with httpUrl (HTTP) or command/args (stdio).
func importFromGemini(configDir, path string) {
	data := readConfigFile(path)
	var cfg struct {
		McpServers map[string]geminiMCPEntry `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		fatalf("parse %s: %v", path, err)
	}
	if len(cfg.McpServers) == 0 {
		fmt.Println("no mcpServers found in Gemini CLI config")
		return
	}
	for name, entry := range cfg.McpServers {
		writeServerYAML(configDir, name, geminiEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in headers with ${ENV_VAR} references")
}

type geminiMCPEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	HTTPUrl string            `json:"httpUrl"` // Gemini CLI uses httpUrl instead of url
	Headers map[string]string `json:"headers"`
}

func geminiEntryToServer(name string, entry geminiMCPEntry) serverYAML {
	sc := serverYAML{Name: name}
	if entry.HTTPUrl != "" {
		sc.Transport = "http"
		sc.URL = entry.HTTPUrl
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

func readConfigFile(path string) []byte {
	info, err := os.Stat(path)
	if err != nil {
		fatalf("stat %s: %v", path, err)
	}
	if info.Size() > maxClaudeConfigBytes {
		fatalf("%s is too large (%d bytes)", path, info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fatalf("read %s: %v", path, err)
	}
	return data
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

// importFromOpenClaw reads an OpenClaw (formerly MoltBot) openclaw.json config.
// Format: {"mcp": {"servers": {"name": {"command": "...", "args": [...], "env": {...}}}}}
func importFromOpenClaw(configDir, path string) {
	data := readConfigFile(path)
	var cfg struct {
		MCP struct {
			Servers map[string]openClawMCPEntry `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		fatalf("parse %s: %v", path, err)
	}
	if len(cfg.MCP.Servers) == 0 {
		fmt.Println("no mcp.servers found in OpenClaw config")
		return
	}
	for name, entry := range cfg.MCP.Servers {
		writeServerYAML(configDir, name, openClawEntryToServer(name, entry))
	}
	fmt.Println("tip: replace any literal tokens in env with ${ENV_VAR} references")
}

type openClawMCPEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

func openClawEntryToServer(name string, entry openClawMCPEntry) serverYAML {
	sc := serverYAML{Name: name}
	if entry.URL != "" {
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

func parseHeaders(pairs []string) map[string]string {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}
