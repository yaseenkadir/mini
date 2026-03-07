package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/server"
)

func main() {
	fs := flag.NewFlagSet("minimcp", flag.ContinueOnError)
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
	fs.Parse(args)

	cfg, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}

	level := resolveLogLevel(cfg, *logLevel)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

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

	logger.Info("minimcp ready")
	if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		logger.Error("serve error", "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: minimcp [--config DIR] <command>

commands:
  serve               Start the MCP proxy (default)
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
  --from-claude PATH  Import servers from Claude Desktop MCP config`)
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
	fmt.Fprintf(os.Stderr, "minimcp: "+format+"\n", args...)
	os.Exit(1)
}
