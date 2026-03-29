package server

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"

	"github.com/mcpmini/mini/internal/transport"
)

// sessionIDPattern matches the UUID v4 format produced by newSessionID.
// We also accept any string of the same character set up to 128 chars to
// interoperate with clients that generate their own IDs.
var sessionIDPattern = regexp.MustCompile(`^[a-f0-9-]{1,128}$`)

// ServeHTTP implements http.Handler so Server can be used as an HTTP MCP endpoint.
// POST /mcp — dispatch a JSON-RPC request; Mcp-Session-Id header tracks session state.
// DELETE /mcp — explicitly terminate a session.
// GET /healthz — returns JSON health info.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		s.serveHealthz(w)
	case "/mcp":
		s.serveMCP(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveHealthz(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
		"ok":       true,
		"sessions": s.sessions.count(),
	})
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodDelete:
		if id := r.Header.Get("Mcp-Session-Id"); id != "" {
			s.sessions.delete(id)
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		s.servePost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) servePost(w http.ResponseWriter, r *http.Request) {
	// Spec: validate Origin to prevent DNS-rebinding / cross-site requests.
	// Browsers always set Origin on cross-origin requests; direct CLI clients do not.
	if origin := r.Header.Get("Origin"); origin != "" && !isSameHost(r, origin) {
		http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
		return
	}

	lr := io.LimitReader(r.Body, 1<<20+1) // +1 to detect over-limit
	body, err := io.ReadAll(lr)
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > 1<<20 {
		// Return a proper JSON-RPC error instead of a raw HTTP 413.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(errorResponse(nil, transport.CodeInvalidParams, "request body exceeds 1MB limit")) //nolint:errcheck
		return
	}

	sessionID := r.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		sessionID = newSessionID()
	} else if !sessionIDPattern.MatchString(sessionID) {
		http.Error(w, "invalid Mcp-Session-Id", http.StatusBadRequest)
		return
	}
	session := s.sessions.getOrCreate(sessionID)

	resp, send := s.handleLine(r.Context(), body, session)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Mcp-Session-Id", sessionID)
	if !send {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	json.NewEncoder(w).Encode(resp) //nolint:errcheck
}

// isSameHost checks that the request Origin matches the server's own host.
// This blocks DNS-rebinding attacks where a malicious page reaches the local daemon.
func isSameHost(r *http.Request, origin string) bool {
	// Strip scheme from origin (e.g. "http://127.0.0.1:4857" → "127.0.0.1:4857")
	for _, prefix := range []string{"https://", "http://"} {
		if len(origin) > len(prefix) && origin[:len(prefix)] == prefix {
			origin = origin[len(prefix):]
			break
		}
	}
	host := r.Host
	if host == "" {
		host = r.Header.Get("X-Forwarded-Host")
	}
	return origin == host
}
