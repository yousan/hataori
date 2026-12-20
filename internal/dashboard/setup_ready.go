package dashboard

import (
	"context"
	"errors"
	"net"
	"time"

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
	l.server.requestMu.Lock()
	if err == nil && !l.server.stopping {
		l.server.localAcceptOnce.Do(func() { close(l.server.localAcceptedLocked()) })
	} else if err != nil {
		l.server.serving = false
	}
	l.server.requestMu.Unlock()
	return conn, err
}

// startupReadyWait bounds how long a sign-in waits for a listener that has
// not started serving yet.
const startupReadyWait = 5 * time.Second

func (s *Server) localAcceptedLocked() chan struct{} {
	if s.localAccepted == nil {
		s.localAccepted = make(chan struct{})
	}
	return s.localAccepted
}

// waitLocalAccepted waits for a real connection to cross the selected listener.
// Dialing its bound address wakes an idle accept loop; neither a successful TCP
// dial alone nor entering Accept proves the HTTP server accepted a connection.
// The public URL can name an SSH forwarding port and must not be dialed here.
func (s *Server) waitLocalAccepted(ctx context.Context, l *listener) error {
	s.requestMu.Lock()
	accepted := s.localAcceptedLocked()
	stopping := s.stopping
	s.requestMu.Unlock()
	if stopping {
		return errors.New("dashboard: selected local listener is not serving")
	}
	select {
	case <-accepted:
		return ctx.Err()
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, startupReadyWait)
	defer cancel()
	// Close also interrupts a dial or wait when Serve fails or shutdown starts.
	if s.requestContext != nil {
		stop := context.AfterFunc(s.requestContext, cancel)
		defer stop()
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", l.ln.Addr().String())
	if err != nil {
		return errors.New("dashboard: selected local listener is not serving")
	}
	defer conn.Close()
	select {
	case <-accepted:
		return ctx.Err()
	case <-ctx.Done():
		return errors.New("dashboard: selected local listener is not serving")
	case <-s.closing:
		return errors.New("dashboard: selected local listener is not serving")
	}
}

// NewReadyLink waits for a selected local server to accept a connection, then
// rechecks its state under the same admission lock as minting, including
// empty/default selection. Explicit or fallback web selection is unchanged.
func (s *Server) NewReadyLink(ctx context.Context, person string, way control.Way) (string, error) {
	l, err := s.listenerOf(way)
	if err != nil {
		return "", err
	}
	if l != nil && l == s.local {
		if err := s.waitLocalAccepted(ctx, l); err != nil {
			return "", err
		}
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if l != nil && l == s.local && (!s.serving || s.stopping) {
		return "", errors.New("dashboard: selected local listener is not serving")
	}
	return s.newLinkLocked(person, way)
}
