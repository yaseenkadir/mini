package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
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
	path := filepath.Join(configDir, "servers", args[0]+".yaml")
	if err := os.Remove(path); err != nil {
		fatalf("remove %s: %v", path, err)
	}
	fmt.Printf("removed %s\n", args[0])
}

func importFromClaude(configDir, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		fatalf("read %s: %v", path, err)
	}

	var claude struct {
		McpServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Env     map[string]string `json:"env"`
			URL     string   `json:"url"`
			Type    string   `json:"type"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &claude); err != nil {
		fatalf("parse %s: %v", path, err)
	}

	if len(claude.McpServers) == 0 {
		fmt.Println("no mcpServers found in config")
		return
	}

	for name, entry := range claude.McpServers {
		sc := serverYAML{Name: name}
		if entry.URL != "" || entry.Type == "sse" || entry.Type == "http" {
			sc.Transport = "http"
			sc.URL = entry.URL
		} else {
			sc.Command = entry.Command
			sc.Args = entry.Args
			for k, v := range entry.Env {
				sc.Env = append(sc.Env, k+"="+v)
			}
		}
		writeServerYAML(configDir, name, sc)
	}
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

func writeServerYAML(configDir, name string, sc serverYAML) {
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
