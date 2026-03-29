package auth

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"golang.org/x/oauth2"

	"github.com/mcpmini/mini/internal/config"
)

func configFrom(ac *config.AuthConfig) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     ac.ClientID,
		ClientSecret: ac.ClientSecret,
		Scopes:       ac.Scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:  ac.AuthURL,
			TokenURL: ac.TokenURL,
		},
	}
}

// PKCEFlow performs OAuth2 Authorization Code + PKCE.
// openBrowser is called with the auth URL; if it returns an error the URL is
// printed to stdout for manual copy-paste.
func PKCEFlow(ctx context.Context, ac *config.AuthConfig, openBrowser func(string) error) (*oauth2.Token, error) {
	cfg := configFrom(ac)

	verifier := oauth2.GenerateVerifier()
	state := oauth2.GenerateVerifier() // also fine for state nonce

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for callback: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	cfg.RedirectURL = redirectURI

	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	if err := openBrowser(authURL); err != nil {
		fmt.Printf("Open this URL in your browser:\n%s\n\n", authURL)
	}

	codeCh := make(chan string, 1)
	srv := &http.Server{Handler: callbackHandler(state, codeCh)}
	go srv.Serve(listener) //nolint:errcheck

	var code string
	select {
	case code = <-codeCh:
	case <-ctx.Done():
		srv.Close()
		return nil, ctx.Err()
	}
	srv.Close()

	return cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
}

// Refresh exchanges a refresh token for a new access token.
func Refresh(ctx context.Context, ac *config.AuthConfig, t *oauth2.Token) (*oauth2.Token, error) {
	src := configFrom(ac).TokenSource(ctx, t)
	return src.Token()
}

func callbackHandler(state string, codeCh chan<- string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		// Write and flush response before signaling — srv.Close() follows immediately.
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintln(w, "<html><body><p>Authorized. You can close this tab.</p></body></html>")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Non-blocking send: if the channel is already full (browser retry,
		// double-click, or network retry), don't leak this goroutine.
		select {
		case codeCh <- q.Get("code"):
		default:
		}
	})
}
