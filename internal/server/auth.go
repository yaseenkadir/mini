package server

import (
	"context"
	"fmt"
	"time"

	"github.com/mcpmini/mini/internal/auth"
	"github.com/mcpmini/mini/internal/config"
)

// handleStartAuth begins an OAuth2 PKCE flow for the named server.
// Returns the authorization URL for the agent to show the user.
// The token is saved and the upstream is reconnected when the callback arrives.
func (s *Server) handleStartAuth(serverName string) (any, error) {
	if !config.ValidServerName.MatchString(serverName) {
		return nil, fmt.Errorf("invalid server name: %q", serverName)
	}

	sc, err := s.loadServerConfig(serverName)
	if err != nil {
		return nil, fmt.Errorf("load server config: %w", err)
	}
	if sc.Auth == nil || sc.Auth.Type != "oauth2" {
		return nil, fmt.Errorf("server %q does not have oauth2 auth configured", serverName)
	}

	authURL, doneCh, err := auth.StartPKCEFlow(context.Background(), sc.Auth)
	if err != nil {
		return nil, fmt.Errorf("start auth flow: %w", err)
	}

	go s.awaitAuthAndReconnect(serverName, sc, doneCh)

	return map[string]any{
		"ok":   true,
		"url":  authURL,
		"note": "Visit the URL in a browser to authorize " + serverName + ". The connection will be re-established automatically once authorized.",
	}, nil
}

func (s *Server) awaitAuthAndReconnect(serverName string, sc config.ServerConfig, doneCh <-chan auth.PKCEResult) {
	result := <-doneCh
	if result.Err != nil {
		s.logger.Error("oauth flow failed", "server", serverName, "err", result.Err)
		return
	}
	if err := auth.Save(s.configDir, serverName, result.Token); err != nil {
		s.logger.Error("save token failed", "server", serverName, "err", err)
		return
	}

	headerName := sc.Auth.Header
	if headerName == "" {
		headerName = "Authorization"
	}
	if sc.Headers == nil {
		sc.Headers = make(map[string]string)
	}
	sc.Headers[headerName] = "Bearer " + result.Token.AccessToken

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.removeServerRuntime(serverName) //nolint:errcheck
	if err := s.AddUpstream(ctx, sc); err != nil {
		s.logger.Error("reconnect after auth failed", "server", serverName, "err", err)
	} else {
		s.logger.Info("reconnected after auth", "server", serverName)
	}
}

// handleAuthStatus reports whether a valid token exists for the named server.
func (s *Server) handleAuthStatus(serverName string) (any, error) {
	if !config.ValidServerName.MatchString(serverName) {
		return nil, fmt.Errorf("invalid server name: %q", serverName)
	}
	t, err := auth.Load(s.configDir, serverName)
	if auth.IsNotFound(err) {
		return map[string]any{"server": serverName, "authorized": false}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load token: %w", err)
	}
	result := map[string]any{
		"server":     serverName,
		"authorized": t.Valid(),
	}
	if !t.Expiry.IsZero() {
		result["expires"] = t.Expiry.Format(time.RFC3339)
	}
	return result, nil
}

func (s *Server) loadServerConfig(serverName string) (config.ServerConfig, error) {
	_, servers, err := config.Load(s.configDir)
	if err != nil {
		return config.ServerConfig{}, err
	}
	for _, sc := range servers {
		if sc.Name == serverName {
			return sc, nil
		}
	}
	return config.ServerConfig{}, fmt.Errorf("server %q not found in config", serverName)
}
