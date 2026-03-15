package server

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
	"github.com/minimcp/minimcp/internal/registry"
	"github.com/minimcp/minimcp/internal/response"
	"github.com/minimcp/minimcp/internal/transport"
)

type Server struct {
	cfg          *config.Config
	configDir    string
	reg          *registry.Registry
	upstreams    map[string]*upstreamServer
	projections  map[string]map[string]*config.ProjectionConfig
	envelope     *response.Builder
	store        *response.Store
	projDefaults *projection.Defaults
	toolSchemas  []map[string]any
	sessions     *sessionStore
	logger       *slog.Logger
	mu           sync.RWMutex
}

func New(cfg *config.Config, logger *slog.Logger) *Server {
	return NewWithConfigDir(cfg, config.DefaultConfigDir(), logger)
}

func NewWithConfigDir(cfg *config.Config, configDir string, logger *slog.Logger) *Server {
	store := mustStore(cfg, logger)
	projections, err := loadServerProjections(configDir)
	if err != nil {
		logger.Warn("failed to load projections", "err", err)
	}
	return &Server{
		cfg:         cfg,
		configDir:   configDir,
		reg:         registry.New(),
		upstreams:   make(map[string]*upstreamServer),
		projections: projections,
		envelope:    response.NewBuilder(store, cfg.InlineThreshold),
		store:       store,
		projDefaults: &projection.Defaults{
			StringLimit:        cfg.DefaultStringLimit,
			ArrayLimit:         cfg.DefaultArrayLimit,
			DepthLimit:         cfg.DefaultDepthLimit,
			ContentFields:      cfg.ContentFields,
			AutoStripThreshold: cfg.AutoStripThreshold,
		},
		toolSchemas: proxyToolSchemas(),
		sessions:    newSessionStore(),
		logger:      logger,
	}
}

func loadServerProjections(configDir string) (map[string]map[string]*config.ProjectionConfig, error) {
	_, servers, err := config.Load(configDir)
	if err != nil {
		return make(map[string]map[string]*config.ProjectionConfig), err
	}
	out := make(map[string]map[string]*config.ProjectionConfig)
	for _, sc := range servers {
		if sc.Projections != nil {
			out[sc.Name] = sc.Projections
		}
	}
	return out, nil
}

func mustStore(cfg *config.Config, logger *slog.Logger) *response.Store {
	dir := cfg.ResponseDir
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".minimcp", "responses")
	}
	ttl, err := time.ParseDuration(cfg.ResponseTTL)
	if err != nil {
		ttl = 168 * time.Hour
	}
	cleanupInterval, err := time.ParseDuration(cfg.ResponseCleanupInterval)
	if err != nil {
		cleanupInterval = time.Hour
	}
	store, err := response.NewStore(dir, ttl, cfg.ResponseDiskBudgetMB, cleanupInterval)
	if err != nil {
		logger.Error("failed to create response store, falling back to tmp", "err", err)
		store, err = response.NewStore(os.TempDir(), ttl, cfg.ResponseDiskBudgetMB, cleanupInterval)
		if err != nil {
			panic("failed to create fallback response store: " + err.Error())
		}
	}
	return store
}

func (s *Server) ToolCount(serverName string) int {
	return s.reg.ToolCount(serverName)
}

func (s *Server) RegisterAction(a config.ActionConfig) {
	s.reg.AddAction(expandActionEnv(a))
}

func (s *Server) LoadActions(configDir string) error {
	actions, err := config.LoadActions(configDir)
	if err != nil {
		return err
	}
	for _, a := range actions {
		s.reg.AddAction(expandActionEnv(a))
	}
	return nil
}

func expandActionEnv(a config.ActionConfig) config.ActionConfig {
	for k, v := range a.DefaultArgs {
		if sv, ok := v.(string); ok {
			a.DefaultArgs[k] = expandEnv(sv)
		}
	}
	return a
}

func (s *Server) AddUpstream(ctx context.Context, sc config.ServerConfig) error {
	conn, err := dialUpstream(ctx, s.logger, s.cfg, sc)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", sc.Name, err)
	}
	return s.registerUpstream(ctx, sc, conn)
}

func dialUpstream(ctx context.Context, logger *slog.Logger, cfg *config.Config, sc config.ServerConfig) (transport.Connection, error) {
	switch sc.Transport {
	case "http", "sse", "streamable":
		return transport.NewHTTPConnection(sc.URL, mergedHeaders(sc), cfg.NoVersionHeader, parseHTTPClientTimeout(sc.HTTPClientTimeout))
	default:
		return transport.NewStdioConnection(ctx, logger, sc.Command, sc.Args, sc.Env)
	}
}

func parseHTTPClientTimeout(spec string) time.Duration {
	if spec == "" || spec == "0" {
		return 0 // NewHTTPConnection uses its own default
	}
	d, err := time.ParseDuration(spec)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

func mergedHeaders(sc config.ServerConfig) map[string]string {
	headers := make(map[string]string)
	for k, v := range sc.Headers {
		headers[k] = resolveHeaderValue(v)
	}
	if sc.Auth != nil {
		applyAuthHeader(headers, sc.Auth)
	}
	return headers
}

func applyAuthHeader(headers map[string]string, auth *config.AuthConfig) {
	token := expandEnv(auth.Token)
	if token == "" {
		return
	}
	name := auth.Header
	if name == "" {
		name = "Authorization"
	}
	if auth.Type == "apikey" {
		headers[name] = token
	} else {
		headers[name] = "Bearer " + token
	}
}

func (s *Server) AddConnection(ctx context.Context, sc config.ServerConfig, conn transport.Connection) error {
	return s.registerUpstream(ctx, sc, conn)
}

func (s *Server) registerUpstream(ctx context.Context, sc config.ServerConfig, conn transport.Connection) error {
	tools, err := conn.ListTools(ctx)
	if err != nil {
		conn.Close()
		return fmt.Errorf("list tools from %s: %w", sc.Name, err)
	}
	u := &upstreamServer{cfg: sc, done: make(chan struct{})}
	if sc.MaxPendingRequests > 0 {
		u.sem = make(chan struct{}, sc.MaxPendingRequests)
	}
	u.conn = conn
	s.mu.Lock()
	s.upstreams[sc.Name] = u
	s.mu.Unlock()
	s.reg.AddServer(sc.Name, tools, sc.Permissions)
	s.logger.Info("upstream registered", "server", sc.Name, "tools", len(tools))
	return nil
}

// Must be called in a goroutine; blocks until ctx is cancelled.
func (s *Server) RunSessionEviction(ctx context.Context, maxIdle time.Duration) {
	ticker := time.NewTicker(maxIdle / 2)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.sessions.evictIdle(maxIdle)
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	upstreams := make([]*upstreamServer, 0, len(s.upstreams))
	for _, u := range s.upstreams {
		upstreams = append(upstreams, u)
	}
	s.mu.Unlock()
	for _, u := range upstreams {
		u.shutdown()
		u.mu.Lock()
		u.conn.Close()
		u.mu.Unlock()
	}
	s.store.Close()
}
