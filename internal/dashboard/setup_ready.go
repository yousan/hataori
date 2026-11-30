package dashboard

import (
	"context"
	"errors"
	"net"

	"github.com/yousan/hataori/internal/control"
)

// LocalReady observes this server's exact selected loopback listener. A
// configured address, bound-but-unserved, native-only or stopping listener
// is not readiness. This observation issues no URL or token.
func (s *Server) LocalReady(listen string) bool {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	return s.serving && !s.stopping && s.local != nil && s.local.listen == listen
}

// Readiness starts only when the selected HTTP server actually enters its
// accept loop, not when configuration is parsed or Serve is merely called.
type setupObservedListener struct {
	net.Listener
	server *Server
}

func (l *setupObservedListener) Accept() (net.Conn, error) {
	l.server.requestMu.Lock()
	stopping := l.server.stopping
	if !stopping {
		l.server.serving = true
	}
	l.server.requestMu.Unlock()
	if stopping {
		return nil, net.ErrClosed
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		l.server.requestMu.Lock()
		l.server.serving = false
		l.server.requestMu.Unlock()
	}
	return conn, err
}

// NewReadyLink observes a selected local server under the same admission
// lock as minting, including empty/default selection. Explicit or fallback
// web selection retains its existing behavior.
func (s *Server) NewReadyLink(_ context.Context, person string, way control.Way) (string, error) {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	l, err := s.listenerOf(way)
	if err != nil {
		return "", err
	}
	if l != nil && l == s.local && (!s.serving || s.stopping) {
		return "", errors.New("dashboard: selected local listener is not serving")
	}
	return s.newLinkLocked(person, way)
}
