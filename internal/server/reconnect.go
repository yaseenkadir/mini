package server

import (
	"context"
	"time"
)

func (s *Server) reconnectLoop(u *upstreamServer) {
	defer u.reconnecting.Store(false)
	backoff := time.Second
	for {
		if !sleepOrStop(u.done, backoff) {
			return
		}
		s.logger.Info("reconnecting upstream", "server", u.cfg.Name, "backoff", backoff)
		if s.tryReconnect(u) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func sleepOrStop(done chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	select {
	case <-done:
		t.Stop()
		return false
	case <-t.C:
		return true
	}
}

func nextBackoff(d time.Duration) time.Duration {
	if d < 64*time.Second {
		return d * 2
	}
	return d
}

func (s *Server) tryReconnect(u *upstreamServer) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	conn, err := dialUpstream(ctx, s.logger, s.cfg, u.cfg)
	cancel()
	if err != nil {
		s.logger.Warn("reconnect failed", "server", u.cfg.Name, "err", err)
		return false
	}
	listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
	tools, err := conn.ListTools(listCtx)
	listCancel()
	if err != nil {
		conn.Close()
		s.logger.Warn("reconnect list tools failed", "server", u.cfg.Name, "err", err)
		return false
	}
	u.mu.Lock()
	select {
	case <-u.done:
		u.mu.Unlock()
		conn.Close()
		return false
	default:
	}
	u.conn = conn
	u.mu.Unlock()
	// Remove before add so tools dropped by the upstream don't linger in the registry.
	s.reg.RemoveServer(u.cfg.Name)
	s.reg.AddServer(u.cfg.Name, tools, u.cfg.Permissions)
	s.logger.Info("upstream reconnected", "server", u.cfg.Name)
	return true
}
