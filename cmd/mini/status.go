package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/mcpmini/mini/internal/config"
	"github.com/mcpmini/mini/internal/server"
)

func runList(configDir string) {
	_, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}
	if len(servers) == 0 {
		fmt.Println("no servers configured")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTRANSPORT\tCOMMAND / URL\tENABLED")
	for _, sc := range servers {
		transport := sc.Transport
		if transport == "" {
			transport = "stdio"
		}
		target := sc.Command
		if sc.URL != "" {
			target = sc.URL
		}
		enabled := "yes"
		if !isEnabled(sc) {
			enabled = "no"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", sc.Name, transport, target, enabled)
	}
	w.Flush()
}

func runStatus(configDir string) {
	cfg, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}
	if len(servers) == 0 {
		fmt.Println("no servers configured")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	injectOAuthTokens(ctx, configDir, servers)

	cfg.ResponseDir = filepath.Join(configDir, "responses")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.NewWithConfigDir(cfg, configDir, logger)
	defer srv.Close()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTRANSPORT\tSTATUS\tTOOLS")
	var anyFailed bool
	for _, sc := range servers {
		if !isEnabled(sc) {
			fmt.Fprintf(w, "%s\t-\tdisabled\t-\n", sc.Name)
			continue
		}
		transport := sc.Transport
		if transport == "" {
			transport = "stdio"
		}
		if err := srv.AddUpstream(ctx, sc); err != nil {
			fmt.Fprintf(w, "%s\t%s\terror: %v\t-\n", sc.Name, transport, err)
			anyFailed = true
			continue
		}
		n := srv.ToolCount(sc.Name)
		fmt.Fprintf(w, "%s\t%s\tok\t%d\n", sc.Name, transport, n)
	}
	w.Flush()
	if anyFailed {
		os.Exit(1)
	}
}
