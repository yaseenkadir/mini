package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/minimcp/minimcp/internal/approval"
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
	projections  map[string]map[string]*config.ProjectionConfig // server → tool → cfg; mutable
	approval     approval.Handler
	envelope     *response.Builder
	store        *response.Store
	projDefaults *projection.Defaults
	toolSchemas  []map[string]any
	logger       *slog.Logger
	mu           sync.RWMutex
}

func New(cfg *config.Config, logger *slog.Logger) *Server {
	return NewWithConfigDir(cfg, config.DefaultConfigDir(), logger)
}

func NewWithConfigDir(cfg *config.Config, configDir string, logger *slog.Logger) *Server {
	store := mustStore(cfg, logger)
	projections, _ := loadServerProjections(configDir)
	return &Server{
		cfg:       cfg,
		configDir: configDir,
		reg:       registry.New(),
		upstreams: make(map[string]*upstreamServer),
		projections: projections,
		approval:  approval.CLIHandler{},
		envelope:  response.NewBuilder(store, cfg.InlineThreshold),
		store:     store,
		projDefaults: &projection.Defaults{
			StringLimit:        cfg.DefaultStringLimit,
			ArrayLimit:         cfg.DefaultArrayLimit,
			DepthLimit:         cfg.DefaultDepthLimit,
			ContentFields:      cfg.ContentFields,
			AutoStripThreshold: cfg.AutoStripThreshold,
		},
		toolSchemas: proxyToolSchemas(),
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
			logger.Error("failed to create fallback response store", "err", err)
			os.Exit(1)
		}
	}
	return store
}

func (s *Server) SetApprovalHandler(h approval.Handler) {
	s.approval = h
}

func (s *Server) AddUpstream(ctx context.Context, sc config.ServerConfig) error {
	conn, err := dialUpstream(ctx, s.logger, sc)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", sc.Name, err)
	}
	return s.registerUpstream(ctx, sc, conn)
}

func dialUpstream(ctx context.Context, logger *slog.Logger, sc config.ServerConfig) (transport.Connection, error) {
	switch sc.Transport {
	case "http", "sse", "streamable":
		return dialHTTP(sc)
	default:
		return transport.NewStdioConnection(ctx, logger, sc.Command, sc.Args, sc.Env)
	}
}

func dialHTTP(sc config.ServerConfig) (transport.Connection, error) {
	return transport.NewHTTPConnection(sc.URL, mergedHeaders(sc))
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

// AddConnection registers an existing connection as an upstream server.
// Useful for testing and for SSE/streamable transports.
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
	u.conn = conn
	s.mu.Lock()
	s.upstreams[sc.Name] = u
	s.mu.Unlock()

	s.reg.AddServer(sc.Name, tools, sc.Permissions)
	s.logger.Info("upstream registered", "server", sc.Name, "tools", len(tools))
	return nil
}

// Serve reads JSON-RPC from in and writes responses to out.
// Blocks until context is cancelled or EOF.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := transport.NewScanner(in)
	session := newSession()

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		resp := s.handleLine(ctx, line, session)
		if err := writeJSON(out, resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handleLine(ctx context.Context, line []byte, session *Session) transport.Response {
	var req transport.Request
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse(nil, transport.CodeParseError, "parse error")
	}

	s.logger.Debug("agent request", "method", req.Method, "id", req.ID)

	result, err := s.dispatch(ctx, req, session)
	if err != nil {
		return errorResponse(req.ID, transport.CodeInternalError, err.Error())
	}
	return okResponse(req.ID, result)
}

func (s *Server) dispatch(ctx context.Context, req transport.Request, session *Session) (any, error) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "tools/list":
		return s.handleToolsList()
	case "tools/call":
		return s.handleToolsCall(ctx, req.Params, session)
	case transport.NotificationInitialized:
		return nil, nil
	default:
		return nil, fmt.Errorf("method not found: %s", req.Method)
	}
}

func (s *Server) handleInitialize(_ json.RawMessage) (any, error) {
	return transport.InitializeResult{
		ProtocolVersion: transport.ProtocolVersion,
		Capabilities:    map[string]any{"tools": map[string]any{}},
		ServerInfo:      transport.ServerInfo{Name: "minimcp", Version: "0.1.0"},
	}, nil
}

func (s *Server) handleToolsList() (any, error) {
	return map[string]any{"tools": s.toolSchemas}, nil
}

func (s *Server) handleToolsCall(ctx context.Context, params json.RawMessage, session *Session) (any, error) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, fmt.Errorf("invalid tools/call params: %w", err)
	}

	result, err := s.routeTool(ctx, call.Name, call.Arguments, session)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	return toolOKResult(result), nil
}

func (s *Server) routeTool(ctx context.Context, name string, args json.RawMessage, session *Session) (any, error) {
	switch name {
	case "discover":
		return s.handleDiscover(ctx, args)
	case "execute":
		return s.handleExecute(ctx, args, session)
	case "execute_protected":
		return s.handleExecuteProtected(ctx, args, session)
	case "configure":
		return s.handleConfigure(ctx, args, session)
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func (s *Server) reconnectLoop(u *upstreamServer) {
	defer u.reconnecting.Store(false)
	backoff := time.Second
	cfg := u.cfg
	for {
		t := time.NewTimer(backoff)
		select {
		case <-u.done:
			t.Stop()
			return
		case <-t.C:
		}
		s.logger.Info("reconnecting upstream", "server", cfg.Name, "backoff", backoff)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		conn, err := dialUpstream(ctx, s.logger, cfg)
		cancel()
		if err != nil {
			s.logger.Warn("reconnect failed", "server", cfg.Name, "err", err)
			if backoff < 64*time.Second {
				backoff *= 2
			}
			continue
		}
		tools, err := conn.ListTools(context.Background())
		if err != nil {
			conn.Close()
			s.logger.Warn("reconnect list tools failed", "server", cfg.Name, "err", err)
			if backoff < 64*time.Second {
				backoff *= 2
			}
			continue
		}
		u.mu.Lock()
		u.conn = conn
		u.mu.Unlock()
		s.reg.AddServer(cfg.Name, tools, cfg.Permissions)
		s.logger.Info("upstream reconnected", "server", cfg.Name)
		return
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

func okResponse(id any, result any) transport.Response {
	raw, _ := json.Marshal(result)
	return transport.Response{JSONRPC: "2.0", ID: id, Result: raw}
}

func errorResponse(id any, code int, msg string) transport.Response {
	return transport.Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &transport.RPCError{Code: code, Message: msg},
	}
}

func toolOKResult(content any) map[string]any {
	var text string
	if s, ok := content.(string); ok {
		text = s // pre-rendered (e.g. YAML)
	} else {
		text = mustJSON(content)
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func toolErrorResult(msg string) map[string]any {
	return map[string]any{
		"isError": true,
		"content": []map[string]any{{"type": "text", "text": msg}},
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}
