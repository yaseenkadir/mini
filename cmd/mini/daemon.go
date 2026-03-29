package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mcpmini/mini/internal/config"
	"github.com/mcpmini/mini/internal/daemon"
	"github.com/mcpmini/mini/internal/server"
)

func runDaemon(configDir string, args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	port := fs.Int("port", -1, "port to listen on (-1 = use daemon_port from config; 0 = OS-assigned random port)")
	logLevel := fs.String("log-level", "", "log level (debug|info|warn|error)")
	fs.Parse(args) //nolint:errcheck

	cfg, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}

	listenPort := cfg.DaemonPort
	if *port >= 0 {
		listenPort = *port
	}

	level := resolveLogLevel(cfg, *logLevel)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	portFile := daemon.PortFile(configDir)
	if daemon.RunningPort(configDir) != 0 {
		fatalf("daemon already running (port file: %s)", portFile)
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

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", listenPort))
	if err != nil {
		fatalf("listen: %v", err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port

	if err := os.WriteFile(portFile, []byte(strconv.Itoa(actualPort)), 0600); err != nil {
		fatalf("write port file: %v", err)
	}
	defer os.Remove(portFile)

	logger.Info("mini daemon listening", "port", actualPort)

	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		// No WriteTimeout: per-call deadlines are enforced by ToolTimeout.
		// A fixed WriteTimeout would silently truncate any tool configured
		// with tool_timeout longer than the cap.
		MaxHeaderBytes: 64 << 10,
	}
	go httpSrv.Serve(ln) //nolint:errcheck

	go srv.RunSessionEviction(ctx, 30*time.Minute)

	<-ctx.Done()
	httpSrv.Shutdown(context.Background()) //nolint:errcheck
}

func runDaemonStatus(configDir string) {
	portFile := daemon.PortFile(configDir)
	data, err := os.ReadFile(portFile)
	if err != nil {
		fmt.Println("daemon: not running")
		return
	}
	portNum, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || portNum < 1 || portNum > 65535 {
		fmt.Printf("daemon: port file %s contains invalid port\n", portFile)
		return
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", portNum))
	if err != nil {
		fmt.Printf("daemon: port file exists (port %d) but not responding\n", portNum)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("daemon: running on port %d — %s\n", portNum, body)
}
