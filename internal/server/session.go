package server

import (
	"sync"

	"github.com/minimcp/minimcp/internal/config"
)

// Session holds per-connection state for one agent.
type Session struct {
	mu          sync.RWMutex
	projections map[string]*config.ProjectionConfig // keyed by "server.tool"
}

func newSession() *Session {
	return &Session{projections: make(map[string]*config.ProjectionConfig)}
}

func (s *Session) SetProjection(toolFullName string, p *config.ProjectionConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projections[toolFullName] = p
}

func (s *Session) GetProjection(toolFullName string) *config.ProjectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projections[toolFullName]
}
