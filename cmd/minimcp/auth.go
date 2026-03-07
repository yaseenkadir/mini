package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/minimcp/minimcp/internal/auth"
	"github.com/minimcp/minimcp/internal/config"
)

func runAuth(configDir string, args []string) {
	fs := flag.NewFlagSet("auth", flag.ExitOnError)
	fs.Parse(args)

	if fs.NArg() == 0 {
		fatalf("usage: minimcp auth <server-name>")
	}
	serverName := fs.Arg(0)

	_, servers, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}

	sc := findServer(servers, serverName)
	if sc == nil {
		fatalf("server not found: %s", serverName)
	}
	if sc.Auth == nil || sc.Auth.Type != "oauth2" {
		fatalf("server %q does not have oauth2 auth configured", serverName)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	fmt.Printf("Authorizing %s...\n", serverName)
	token, err := auth.PKCEFlow(ctx, sc.Auth, openBrowser)
	if err != nil {
		fatalf("auth flow: %v", err)
	}

	if err := auth.Save(configDir, serverName, token); err != nil {
		fatalf("save token: %v", err)
	}

	expiry := token.Expiry
	if expiry.IsZero() {
		fmt.Printf("authorized %s (no expiry)\n", serverName)
	} else {
		fmt.Printf("authorized %s (expires %s)\n", serverName, expiry.Format(time.RFC3339))
	}
}

// injectOAuthTokens loads stored OAuth tokens and injects them into sc.Headers
// before the server dials its upstreams.
func injectOAuthTokens(ctx context.Context, configDir string, servers []config.ServerConfig) {
	for i := range servers {
		sc := &servers[i]
		if sc.Auth == nil || sc.Auth.Type != "oauth2" {
			continue
		}
		t, err := auth.Load(configDir, sc.Name)
		if auth.IsNotFound(err) {
			continue
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "minimcp: load token for %s: %v\n", sc.Name, err)
			continue
		}

		if !t.Valid() {
			if t.RefreshToken == "" {
				fmt.Fprintf(os.Stderr, "minimcp: token for %s is expired — run: minimcp auth %s\n", sc.Name, sc.Name)
				continue
			}
			t, err = auth.Refresh(ctx, sc.Auth, t)
			if err != nil {
				fmt.Fprintf(os.Stderr, "minimcp: refresh token for %s failed — run: minimcp auth %s\n", sc.Name, sc.Name)
				continue
			}
			if saveErr := auth.Save(configDir, sc.Name, t); saveErr != nil {
				fmt.Fprintf(os.Stderr, "minimcp: save refreshed token for %s: %v\n", sc.Name, saveErr)
			}
		}

		headerName := sc.Auth.Header
		if headerName == "" {
			headerName = "Authorization"
		}
		if sc.Headers == nil {
			sc.Headers = make(map[string]string)
		}
		sc.Headers[headerName] = "Bearer " + t.AccessToken
	}
}

func findServer(servers []config.ServerConfig, name string) *config.ServerConfig {
	for i := range servers {
		if servers[i].Name == name {
			return &servers[i]
		}
	}
	return nil
}

func openBrowser(url string) error {
	var cmd string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
	case "linux":
		cmd = "xdg-open"
	case "windows":
		cmd = "start"
	default:
		return fmt.Errorf("unsupported platform")
	}
	return exec.Command(cmd, url).Start()
}
