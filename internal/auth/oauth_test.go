package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/mcpmini/mini/internal/auth"
	"github.com/mcpmini/mini/internal/config"
)

// mockAuthServer is a minimal OAuth2 server for testing.
type mockAuthServer struct {
	srv          *httptest.Server
	accessToken  string
	refreshToken string
	refreshed    bool
}

func newMockAuthServer(t *testing.T) *mockAuthServer {
	t.Helper()
	m := &mockAuthServer{
		accessToken:  "test-access-token",
		refreshToken: "test-refresh-token",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", m.handleToken)
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockAuthServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.FormValue("grant_type") == "refresh_token" {
		m.refreshed = true
		m.accessToken = "refreshed-access-token"
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"access_token":  m.accessToken,
		"refresh_token": m.refreshToken,
		"token_type":    "Bearer",
		"expires_in":    3600,
	})
}

func (m *mockAuthServer) authConfig() *config.AuthConfig {
	return &config.AuthConfig{
		Type:     "oauth2",
		ClientID: "test-client-id",
		AuthURL:  m.srv.URL + "/authorize", // doesn't need to exist; we skip it
		TokenURL: m.srv.URL + "/token",
	}
}

// simulateBrowser parses the auth URL that PKCEFlow generates, then fires the
// callback asynchronously so PKCEFlow's select can receive the code.
// This avoids the deadlock where openBrowser blocks waiting for the callback
// server to respond while PKCEFlow is also inside openBrowser.
func simulateBrowser(authURL string) error {
	parsed, err := url.Parse(authURL)
	if err != nil {
		return err
	}
	q := parsed.Query()
	state := q.Get("state")
	redirectURI := q.Get("redirect_uri")

	callbackURL := redirectURI + "?code=test-auth-code&state=" + url.QueryEscape(state)
	go http.Get(callbackURL) //nolint:errcheck
	return nil
}

func TestPKCEFlowEndToEnd(t *testing.T) {
	mock := newMockAuthServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	token, err := auth.PKCEFlow(ctx, mock.authConfig(), simulateBrowser)
	if err != nil {
		t.Fatalf("PKCEFlow: %v", err)
	}
	if token.AccessToken != "test-access-token" {
		t.Errorf("access token = %q, want %q", token.AccessToken, "test-access-token")
	}
	if token.RefreshToken != "test-refresh-token" {
		t.Errorf("refresh token = %q, want %q", token.RefreshToken, "test-refresh-token")
	}
	if token.Expiry.IsZero() {
		t.Error("expected non-zero expiry")
	}
}

func TestRefresh(t *testing.T) {
	mock := newMockAuthServer(t)
	dir := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	token, err := auth.PKCEFlow(ctx, mock.authConfig(), simulateBrowser)
	if err != nil {
		t.Fatalf("PKCEFlow: %v", err)
	}
	if err := auth.Save(dir, "srv", token); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Force expiry so Refresh is needed.
	loaded, _ := auth.Load(dir, "srv")
	loaded.Expiry = time.Now().Add(-time.Hour)

	mock.accessToken = "refreshed-access-token"
	newTok, err := auth.Refresh(context.Background(), mock.authConfig(), loaded)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if !mock.refreshed {
		t.Error("expected /token to be called with grant_type=refresh_token")
	}
	if newTok.AccessToken != "refreshed-access-token" {
		t.Errorf("access token = %q, want %q", newTok.AccessToken, "refreshed-access-token")
	}
}

func TestTokenSaveLoad(t *testing.T) {
	mock := newMockAuthServer(t)
	dir := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	token, err := auth.PKCEFlow(ctx, mock.authConfig(), simulateBrowser)
	if err != nil {
		t.Fatalf("PKCEFlow: %v", err)
	}
	if err := auth.Save(dir, "myserver", token); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := auth.Load(dir, "myserver")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.AccessToken != token.AccessToken {
		t.Errorf("loaded token = %q, want %q", loaded.AccessToken, token.AccessToken)
	}
	if !loaded.Valid() {
		t.Error("loaded token should be valid")
	}
}

func TestStartPKCEFlow_nonBlocking(t *testing.T) {
	mock := newMockAuthServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	authURL, doneCh, err := auth.StartPKCEFlow(ctx, mock.authConfig())
	if err != nil {
		t.Fatalf("StartPKCEFlow: %v", err)
	}
	if authURL == "" {
		t.Fatal("expected non-empty auth URL")
	}
	// Simulate browser completing the flow.
	simulateBrowser(authURL) //nolint:errcheck
	result := <-doneCh
	if result.Err != nil {
		t.Fatalf("StartPKCEFlow result error: %v", result.Err)
	}
	if result.Token.AccessToken != "test-access-token" {
		t.Errorf("access token = %q, want %q", result.Token.AccessToken, "test-access-token")
	}
}

func TestIsNotFound(t *testing.T) {
	_, err := auth.Load(t.TempDir(), "nonexistent")
	if !auth.IsNotFound(err) {
		t.Errorf("expected IsNotFound=true for missing token, got false (err: %v)", err)
	}
}

func TestTokenValidAfterForcedExpiry(t *testing.T) {
	mock := newMockAuthServer(t)
	dir := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	token, err := auth.PKCEFlow(ctx, mock.authConfig(), simulateBrowser)
	if err != nil {
		t.Fatalf("PKCEFlow: %v", err)
	}
	if err := auth.Save(dir, "srv", token); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, _ := auth.Load(dir, "srv")
	loaded.Expiry = time.Now().Add(-time.Hour)
	auth.Save(dir, "srv", loaded) //nolint:errcheck

	reloaded, _ := auth.Load(dir, "srv")
	if reloaded.Valid() {
		t.Error("token should be invalid after forced expiry")
	}
}
