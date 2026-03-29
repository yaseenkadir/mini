package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mcpmini/mini/internal/config"
	"github.com/mcpmini/mini/internal/daemon"
	"github.com/mcpmini/mini/internal/proxy"
	"github.com/mcpmini/mini/internal/server"
)

func main() {
	fs := flag.NewFlagSet("mini", flag.ContinueOnError)
	configDir := fs.String("config", config.DefaultConfigDir(), "config directory")
	fs.Usage = usage
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}

	args := fs.Args()
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}

	switch cmd {
	case "serve":
		runServe(*configDir, args)
	case "daemon":
		if len(args) > 0 && args[0] == "status" {
			runDaemonStatus(*configDir)
		} else {
			runDaemon(*configDir, args)
		}
	case "ls":
		runList(*configDir)
	case "add":
		runAdd(*configDir, args)
	case "rm", "remove":
		runRemove(*configDir, args)
	case "status":
		runStatus(*configDir)
	case "cleanup":
		runCleanup(*configDir)
	case "auth":
		runAuth(*configDir, args)
	case "bench":
		runBench(args)
	case "test":
		runTest(*configDir, args)
	case "init":
		runInit(*configDir, args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		usage()
		os.Exit(2)
	}
}

func runServe(configDir string, args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	logLevel := fs.String("log-level", "", "log level (debug|info|warn|error)")
	httpAddr := fs.String("http", "", "also listen for HTTP MCP connections on this address (e.g. :4857)")
	standalone := fs.Bool("standalone", false, "skip daemon detection, serve directly (useful for debugging)")
	fs.Parse(args) //nolint:errcheck

	cfg, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}

	level := resolveLogLevel(cfg, *logLevel)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if !*standalone && *httpAddr == "" {
		if err := tryProxyMode(configDir, logger); err == nil {
			return
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	injectOAuthTokens(ctx, configDir, servers)

	srv := server.NewWithConfigDir(cfg, configDir, logger)
	defer srv.Close()

	for _, sc := range servers {
		if isEnabled(sc) {
			if err := srv.AddUpstream(ctx, sc); err != nil {
				logger.Error("failed to connect upstream", "server", sc.Name, "err", err)
				os.Exit(1)
			}
		}
	}

	if err := srv.LoadActions(configDir); err != nil {
		logger.Warn("failed to load actions", "err", err)
	}

	if *httpAddr != "" {
		go func() {
			logger.Info("mini HTTP listening", "addr", *httpAddr)
			if err := http.ListenAndServe(*httpAddr, srv); err != nil && ctx.Err() == nil {
				logger.Error("HTTP server error", "err", err)
			}
		}()
	}

	logger.Info("mini ready")
	if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		logger.Error("serve error", "err", err)
		os.Exit(1)
	}
}

// tryProxyMode tries to connect to (or start) the daemon and proxy stdio to it.
// Returns nil on clean proxy exit, non-nil if daemon is unavailable.
func tryProxyMode(configDir string, logger *slog.Logger) error {
	port := daemon.RunningPort(configDir)
	if port == 0 {
		var err error
		port, err = daemon.Start(configDir, 3*time.Second)
		if err != nil {
			logger.Warn("daemon unavailable, running standalone", "err", err)
			return err
		}
	}
	sessionID := daemon.NewSessionID()
	logger.Info("connected to mini daemon", "port", port, "session", sessionID)
	return proxy.Run(port, sessionID, os.Stdin, os.Stdout)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: mini [--config DIR] <command>

commands:
  serve               Start the MCP proxy (default, stdio)
  daemon              Run as a shared background daemon (HTTP)
  daemon status       Show whether the daemon is running
  ls                  List configured servers
  add NAME [flags]    Add a server
  rm NAME             Remove a server
  status              Show server health
  cleanup             Delete expired response files
  auth NAME           Authorize a server via OAuth2 (PKCE flow)
  bench [--server S]  Token reduction benchmark across projection modes
  test [--timeout T]  CI-safe health check (exits 1 on any failure)
  init [--yes]        Interactive setup wizard

add flags:
  --url URL           HTTP/SSE server URL
  --cmd CMD [ARGS]    Stdio command (default if no --url)
  --header K=V        HTTP header (repeatable)
  --protected TOOL    Mark tool as protected (repeatable)
  --from-claude PATH  Import from Claude Desktop / Claude Code config JSON
  --from-cursor PATH  Import from Cursor mcp.json
  --from-codex PATH   Import from Codex config.toml
  --from-gemini PATH  Import from Gemini CLI settings.json`)
}

func resolveLogLevel(cfg *config.Config, override string) slog.Level {
	raw := cfg.LogLevel
	if override != "" {
		raw = override
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(raw))
	return level
}

func isEnabled(sc config.ServerConfig) bool {
	return sc.Enabled == nil || *sc.Enabled
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "mini: "+format+"\n", args...)
	os.Exit(1)
}
