package server

import (
	"crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/transport"
)

// Session holds per-connection state for one agent.
type Session struct {
	mu          sync.RWMutex
	projections map[string]*config.ProjectionConfig
	conns       map[string]transport.Connection
	lastUsed    time.Time

	totalCalls     atomic.Int64
	totalErrors    atomic.Int64
	totalLatencyMs atomic.Int64
	estTokensSaved atomic.Int64
}

func newSession() *Session {
	return &Session{
		projections: make(map[string]*config.ProjectionConfig),
		conns:       make(map[string]transport.Connection),
		lastUsed:    time.Now(),
	}
}

func (s *Session) SetProjection(toolFullName string, p *config.ProjectionConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projections[toolFullName] = p
	s.lastUsed = time.Now()
}

func (s *Session) GetProjection(toolFullName string) *config.ProjectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projections[toolFullName]
}

// GetConn returns the per-session connection for serverName, or nil if none.
func (s *Session) GetConn(serverName string) transport.Connection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conns[serverName]
}

// GetOrSetConn atomically stores conn for serverName if no connection exists yet.
// If a connection was already set (by a concurrent goroutine), conn is closed and
// the existing connection is returned. This prevents duplicate dial races.
func (s *Session) GetOrSetConn(serverName string, conn transport.Connection) transport.Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing := s.conns[serverName]; existing != nil {
		conn.Close()
		return existing
	}
	s.conns[serverName] = conn
	return conn
}

// Close closes all per-session upstream connections.
func (s *Session) Close() {
	s.mu.Lock()
	for _, conn := range s.conns {
		conn.Close()
	}
	s.conns = make(map[string]transport.Connection)
	s.mu.Unlock()
}

func (s *Session) touch() {
	s.mu.Lock()
	s.lastUsed = time.Now()
	s.mu.Unlock()
}

func (s *Session) recordCall(latencyMs, tokensSaved int64, isErr bool) {
	s.totalCalls.Add(1)
	s.totalLatencyMs.Add(latencyMs)
	s.estTokensSaved.Add(tokensSaved)
	if isErr {
		s.totalErrors.Add(1)
	}
}

func (s *Session) metrics() map[string]any {
	calls := s.totalCalls.Load()
	totalMs := s.totalLatencyMs.Load()
	m := map[string]any{
		"calls":              calls,
		"errors":             s.totalErrors.Load(),
		"est_tokens_saved":   s.estTokensSaved.Load(),
		"total_latency_ms":   totalMs,
	}
	if calls > 0 {
		m["avg_latency_ms"] = totalMs / calls
	}
	return m
}

func (s *Session) idleSince(deadline time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastUsed.Before(deadline)
}

type sessionStore struct {
	mu       sync.Mutex
	sessions map[string]*Session
}

func newSessionStore() *sessionStore {
	return &sessionStore{sessions: make(map[string]*Session)}
}

func (st *sessionStore) getOrCreate(id string) *Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, ok := st.sessions[id]
	if !ok {
		s = newSession()
		st.sessions[id] = s
	}
	s.touch()
	return s
}

func (st *sessionStore) get(id string) *Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.sessions[id]
}

func (st *sessionStore) delete(id string) {
	st.mu.Lock()
	s := st.sessions[id]
	delete(st.sessions, id)
	st.mu.Unlock()
	if s != nil {
		s.Close()
	}
}

func (st *sessionStore) count() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.sessions)
}

func (st *sessionStore) snapshotSessions() []*Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]*Session, 0, len(st.sessions))
	for _, s := range st.sessions {
		out = append(out, s)
	}
	return out
}

func (st *sessionStore) aggregateMetrics() map[string]any {
	sessions := st.snapshotSessions()
	var totalCalls, totalErrors, totalLatencyMs, totalTokensSaved int64
	for _, s := range sessions {
		totalCalls += s.totalCalls.Load()
		totalErrors += s.totalErrors.Load()
		totalLatencyMs += s.totalLatencyMs.Load()
		totalTokensSaved += s.estTokensSaved.Load()
	}
	m := map[string]any{
		"active":           len(sessions),
		"calls":            totalCalls,
		"errors":           totalErrors,
		"est_tokens_saved": totalTokensSaved,
	}
	if totalCalls > 0 {
		m["avg_latency_ms"] = totalLatencyMs / totalCalls
	}
	return m
}

func (st *sessionStore) evictIdle(maxAge time.Duration) {
	deadline := time.Now().Add(-maxAge)
	st.mu.Lock()
	var toClose []*Session
	for id, s := range st.sessions {
		if s.idleSince(deadline) {
			toClose = append(toClose, s)
			delete(st.sessions, id)
		}
	}
	st.mu.Unlock()
	for _, s := range toClose {
		s.Close()
	}
}

func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
