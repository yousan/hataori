package dashboard

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
)

const memberSessionPrefix = "m1."
const DashboardAccessPath = "/api/dashboard-access"

// MemberReady observes the selected browser listener, never Native or a mere
// configured/bound address. Observation and minting share admission locking.
func (s *Server) MemberReady(way control.Way) bool {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	return s.memberReadyLocked(way)
}
func (s *Server) memberReadyLocked(way control.Way) bool {
	if s.stopping {
		return false
	}
	switch way {
	case control.WayLocal:
		return s.local != nil && s.serving
	case control.WayWeb:
		return s.web != nil && s.webServing
	}
	return false
}

type memberObservedWebListener struct {
	net.Listener
	server *Server
}

func (l *memberObservedWebListener) Accept() (net.Conn, error) {
	l.server.requestMu.Lock()
	stopping := l.server.stopping
	if !stopping {
		l.server.webServing = true
		l.server.webEnteredOnce.Do(func() { close(l.server.webEnteredLocked()) })
	}
	l.server.requestMu.Unlock()
	if stopping {
		return nil, net.ErrClosed
	}
	conn, e := l.Listener.Accept()
	if e != nil {
		l.server.requestMu.Lock()
		l.server.webServing = false
		l.server.requestMu.Unlock()
	}
	return conn, e
}

func (s *Server) webEnteredLocked() chan struct{} {
	if s.webEntered == nil {
		s.webEntered = make(chan struct{})
	}
	return s.webEntered
}

// waitWebServing waits, bounded, for the web serve goroutine to enter its
// accept loop, which is what MemberReady observes for the web way. It reports
// readiness only through that later observation: a listener that failed after
// entering Accept is refused there.
func (s *Server) waitWebServing(ctx context.Context) error {
	s.requestMu.Lock()
	entered := s.webEnteredLocked()
	stopping, serving := s.stopping, s.webServing
	s.requestMu.Unlock()
	if stopping {
		return errors.New("dashboard: selected web listener is not serving")
	}
	if serving {
		return ctx.Err()
	}
	select {
	case <-entered:
		return ctx.Err()
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, startupReadyWait)
	defer cancel()
	select {
	case <-entered:
		return ctx.Err()
	case <-ctx.Done():
	case <-s.closing:
	}
	return errors.New("dashboard: selected web listener is not serving")
}

// WaitMemberReady is MemberReady after a bounded wait for the listener of way
// to start serving, so a request that arrives between daemon start and the
// serve goroutine is not reported as not serving. It ends early when ctx ends
// or the dashboard closes, and issues no URL or token.
func (s *Server) WaitMemberReady(ctx context.Context, way control.Way) bool {
	switch {
	case way == control.WayLocal && s.local != nil:
		if s.waitLocalAccepted(ctx, s.local) != nil {
			return false
		}
	case way == control.WayWeb && s.web != nil:
		if s.waitWebServing(ctx) != nil {
			return false
		}
	}
	return s.MemberReady(way)
}

// NewMemberLink mints a personal scoped link only after current authorization
// and actual listener observation. References/descriptors alone never mint.
// It first waits, as WaitMemberReady does, for the selected listener to serve,
// so a request that arrives before the serve goroutine is not refused as not
// serving.
func (s *Server) NewMemberLink(ctx context.Context, g control.DashboardGrant, way control.Way) (string, error) {
	if s.MemberFor == nil || !s.WaitMemberReady(ctx, way) {
		return "", errors.New("dashboard: approved route is not serving")
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if !s.memberReadyLocked(way) || s.MemberFor == nil {
		return "", errors.New("dashboard: approved route is not serving")
	}
	if a, ok := s.MemberFor(ctx, g, way); !ok || a == nil {
		return "", control.ErrForbidden
	}
	l, e := s.listenerOf(way)
	if e != nil || l == nil {
		return "", control.ErrForbidden
	}
	token, sum, e := secret()
	if e != nil {
		return "", e
	}
	s.mu.Lock()
	sweep(s.links, s.now())
	s.links[sum] = link{person: g.Requester, member: &g, way: way, exp: s.now().Add(s.linkTTL)}
	s.mu.Unlock()
	return l.base.String() + SignInPath + "#t=" + token, nil
}

type memberClaims struct {
	Grant   control.DashboardGrant `json:"grant"`
	Expires int64                  `json:"expires"`
	Nonce   [16]byte               `json:"nonce"`
}

func (s *Server) memberMAC(way control.Way, payload []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("hataori scoped member session 1\x00"))
	m.Write([]byte(way))
	m.Write([]byte{0})
	m.Write(payload)
	return m.Sum(nil)
}
func (s *Server) memberExchange(w http.ResponseWriter, r *http.Request, l *listener, g control.DashboardGrant) {
	if !s.MemberReady(l.way) || s.MemberFor == nil {
		http.Error(w, "approved route is not serving", http.StatusUnauthorized)
		return
	}
	if a, ok := s.MemberFor(r.Context(), g, l.way); !ok || a == nil {
		http.Error(w, "approval is no longer current", http.StatusUnauthorized)
		return
	}
	c := memberClaims{Grant: g, Expires: s.now().Add(l.ttl).Unix()}
	if _, e := rand.Read(c.Nonce[:]); e != nil {
		http.Error(w, "cannot make a session", http.StatusInternalServerError)
		return
	}
	payload, e := json.Marshal(c)
	if e != nil {
		http.Error(w, "cannot make a session", http.StatusInternalServerError)
		return
	}
	token := memberSessionPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(s.memberMAC(l.way, payload))
	// No passkey registration proof: it could bypass this distinct grant.
	writeJSON(w, signedIn{Session: token})
}
func memberReadRoute(path string) bool {
	switch path {
	case ThreadsPath, ThreadPath, ThreadEventsPath, EventsPath, TerminalPath, ScopesPath, LayoutPath, WorkspacePath, LimitsPath, ClientsPath, MePath, ActMayPath, OperateMayPath, DashboardAccessPath, PluginViewsPath, PluginViewPath:
		return true
	}
	return false
}
func (s *Server) memberSessionFrom(r *http.Request, l *listener, token string) (session, bool) {
	if l.native != nil || s.MemberFor == nil || !memberReadRoute(r.URL.Path) || len(token) > 8192 {
		return session{}, false
	}
	body, sig, ok := strings.Cut(strings.TrimPrefix(token, memberSessionPrefix), ".")
	if !ok {
		return session{}, false
	}
	payload, e1 := base64.RawURLEncoding.DecodeString(body)
	mac, e2 := base64.RawURLEncoding.DecodeString(sig)
	if e1 != nil || e2 != nil || !hmac.Equal(mac, s.memberMAC(l.way, payload)) {
		return session{}, false
	}
	var c memberClaims
	if e := json.Unmarshal(payload, &c); e != nil {
		return session{}, false
	}
	now := s.now()
	exp := time.Unix(c.Expires, 0)
	if !now.Before(exp) || exp.After(now.Add(l.ttl+time.Minute)) {
		return session{}, false
	}
	a, ok := s.MemberFor(r.Context(), c.Grant, l.way)
	if !ok || a == nil {
		return session{}, false
	}
	return session{claims: claims{member: true, person: c.Grant.Requester, exp: exp}, sum: sha256.Sum256([]byte(token)), api: a}, true
}
func (s *Server) memberRoutes() {
	s.mux.HandleFunc("GET "+DashboardAccessPath, func(w http.ResponseWriter, r *http.Request) {
		ss := sessionOf(r)
		may := !ss.member && s.MayDecide != nil && s.MayDecide(r.Context(), ss.person)
		writeJSON(w, struct {
			May bool `json:"may"`
		}{may})
	})
	s.mux.HandleFunc("POST "+DashboardAccessPath, func(w http.ResponseWriter, r *http.Request) {
		ss := sessionOf(r)
		if ss.member || s.MemberDecision == nil || s.MayDecide == nil || !s.MayDecide(r.Context(), ss.person) {
			http.Error(w, "only the current owner may decide", http.StatusForbidden)
			return
		}
		var in control.DashboardSetupRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		if e := d.Decode(&in); e != nil || !control.DashboardDecisionAction(in.Action) {
			http.Error(w, "invalid exact decision", http.StatusBadRequest)
			return
		}
		if e := d.Decode(new(any)); e != io.EOF {
			http.Error(w, "invalid exact decision", http.StatusBadRequest)
			return
		}
		out, e := s.MemberDecision(r.Context(), ss.person, in)
		if e != nil {
			http.Error(w, "decision is stale, denied or unavailable; inspect the current request", http.StatusForbidden)
			return
		}
		writeJSON(w, out)
	})
}
