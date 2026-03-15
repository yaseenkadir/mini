package server

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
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
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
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
