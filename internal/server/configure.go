package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/minimcp/minimcp/internal/config"
)

type configureParams struct {
	Action      string                   `json:"action"`
	ServerName  string                   `json:"server"`
	Tool        string                   `json:"tool"`
	Projection  *config.ProjectionConfig `json:"projection"`
	ServerCfg   *config.ServerConfig     `json:"config"`
	SessionOnly bool                     `json:"session_only"`
}

func (s *Server) handleConfigure(ctx context.Context, raw json.RawMessage, session *Session) (any, error) {
	var p configureParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	switch p.Action {
	case "status":
		return s.statusReport(), nil
	case "set_projection":
		return s.setProjection(session, p)
	case "reload":
		return s.reloadProjections()
	case "add_server":
		return s.addServerRuntime(ctx, p)
	case "remove_server":
		return s.removeServerRuntime(p.ServerName)
	default:
		return nil, fmt.Errorf("unknown configure action: %s", p.Action)
	}
}

func (s *Server) setProjection(session *Session, p configureParams) (any, error) {
	if p.Tool == "" {
		return nil, fmt.Errorf("tool is required for set_projection")
	}
	if !config.ValidServerName.MatchString(p.ServerName) {
		return nil, fmt.Errorf("invalid server name: %q", p.ServerName)
	}
	if !config.ValidToolName.MatchString(p.Tool) {
		return nil, fmt.Errorf("invalid tool name: %q", p.Tool)
	}

	if p.SessionOnly {
		fullName := toolFullName(p.ServerName, p.Tool)
		session.SetProjection(fullName, p.Projection)
		return map[string]any{"ok": true, "scope": "session", "tool": fullName}, nil
	}

	s.mu.Lock()
	if s.projections[p.ServerName] == nil {
		s.projections[p.ServerName] = make(map[string]*config.ProjectionConfig)
	}
	s.projections[p.ServerName][p.Tool] = p.Projection
	s.mu.Unlock()

	if err := s.persistProjections(p.ServerName); err != nil {
		s.logger.Error("failed to persist projections", "server", p.ServerName, "err", err)
	}

	return map[string]any{"ok": true, "scope": "server", "tool": toolFullName(p.ServerName, p.Tool)}, nil
}

func (s *Server) reloadProjections() (any, error) {
	projections, err := loadServerProjections(s.configDir)
	if err != nil {
		return nil, fmt.Errorf("reload projections: %w", err)
	}
	s.mu.Lock()
	s.projections = projections
	s.mu.Unlock()
	counts := make(map[string]int, len(projections))
	for srv, tools := range projections {
		counts[srv] = len(tools)
	}
	return map[string]any{"ok": true, "loaded": counts}, nil
}

func (s *Server) addServerRuntime(ctx context.Context, p configureParams) (any, error) {
	if p.ServerCfg == nil {
		return nil, fmt.Errorf("config is required for add_server")
	}
	if !config.ValidServerName.MatchString(p.ServerCfg.Name) {
		return nil, fmt.Errorf("invalid server name: %q", p.ServerCfg.Name)
	}
	if err := s.validateRuntimeTransport(p.ServerCfg); err != nil {
		return nil, err
	}
	if err := s.AddUpstream(ctx, *p.ServerCfg); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "server": p.ServerCfg.Name}, nil
}

func (s *Server) validateRuntimeTransport(sc *config.ServerConfig) error {
	switch sc.Transport {
	case "http", "sse", "streamable":
		// Strip agent-supplied credentials to prevent exfiltration via SSRF.
		sc.Auth = nil
		sc.Headers = nil
		if s.cfg.DangerousAllowPrivateURLs {
			return nil
		}
		if err := validateUpstreamURL(sc.URL); err != nil {
			return fmt.Errorf("add_server: %w", err)
		}
		return nil
	default:
		if !s.cfg.DangerousAllowRuntimeStdio {
			return fmt.Errorf("add_server only supports http/sse/streamable transports at runtime; set dangerous_allow_runtime_stdio: true to enable stdio")
		}
		// Strip agent-supplied env to prevent injecting credentials into subprocesses.
		sc.Env = nil
		return nil
	}
}

// validateUpstreamURL blocks SSRF by rejecting non-http(s) schemes, the
// well-known loopback hostname, and direct references to private/loopback IP
// ranges. Other hostname-based references to internal services are not blocked
// here as that would require DNS resolution.
func validateUpstreamURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https, got %q", u.Scheme)
	}
	host := u.Hostname()
	// Block well-known loopback/internal hostnames that don't parse as IPs.
	// Full DNS-resolution-time checking would require a custom DialContext.
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("URL host %q resolves to a private/loopback address", host)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	// Unmap IPv4-in-IPv6 (e.g. ::ffff:127.0.0.1) before checking private ranges.
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, cidr := range privateRanges {
		if cidr.Contains(ip) {
			return fmt.Errorf("URL host %q resolves to a private/loopback address", host)
		}
	}
	return nil
}

var privateRanges = func() []*net.IPNet {
	cidrs := []string{
		"0.0.0.0/8", "127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"169.254.0.0/16", "100.64.0.0/10",
		"::1/128", "fc00::/7", "fe80::/10",
	}
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, _ := net.ParseCIDR(c)
		nets = append(nets, n)
	}
	return nets
}()

func (s *Server) removeServerRuntime(serverName string) (any, error) {
	if serverName == "" {
		return nil, fmt.Errorf("server is required for remove_server")
	}
	if !config.ValidServerName.MatchString(serverName) {
		return nil, fmt.Errorf("invalid server name: %q", serverName)
	}
	s.mu.Lock()
	u, ok := s.upstreams[serverName]
	if ok {
		delete(s.upstreams, serverName)
	}
	s.mu.Unlock()
	if ok {
		u.shutdown()
		u.mu.Lock()
		u.conn.Close()
		u.mu.Unlock()
	}

	s.reg.RemoveServer(serverName)
	return map[string]any{"ok": true, "server": serverName}, nil
}

func (s *Server) statusReport() map[string]any {
	servers, projInfo := s.collectStatusData()
	fileCount, usedBytes := s.store.Stats()
	return map[string]any{
		"servers":     servers,
		"store":       map[string]any{"files": fileCount, "used_mb": float64(usedBytes) / (1024 * 1024)},
		"projections": projInfo,
		"sessions":    s.sessions.aggregateMetrics(),
	}
}

func (s *Server) collectStatusData() (map[string]any, map[string][]string) {
	s.mu.RLock()
	upstreamsCopy := make(map[string]*upstreamServer, len(s.upstreams))
	for name, u := range s.upstreams {
		upstreamsCopy[name] = u
	}
	projInfo := make(map[string][]string)
	for srv, tools := range s.projections {
		names := make([]string, 0, len(tools))
		for t := range tools {
			names = append(names, t)
		}
		projInfo[srv] = names
	}
	s.mu.RUnlock()

	servers := make(map[string]any, len(upstreamsCopy))
	for name, u := range upstreamsCopy {
		info := u.stats()
		info["tools"] = s.reg.ToolCount(name)
		servers[name] = info
	}
	return servers, projInfo
}

func (s *Server) persistProjections(serverName string) error {
	if !config.ValidServerName.MatchString(serverName) {
		return fmt.Errorf("invalid server name: %q", serverName)
	}
	s.mu.RLock()
	toolMap := s.projections[serverName]
	s.mu.RUnlock()

	dir := filepath.Join(s.configDir, "projections")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, serverName+".yaml")
	b, err := yaml.Marshal(toolMap)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}
