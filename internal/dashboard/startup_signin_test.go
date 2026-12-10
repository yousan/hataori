package dashboard

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// startupListener holds the first real Accept at a known scheduling boundary.
// Observing Addr after construction synchronizes a sign-in's readiness dial,
// without polling, sleeps, or a production-only test hook.
type startupListener struct {
	net.Listener
	entered, release, dial, closed chan struct{}
	enterOnce, dialOnce, closeOnce sync.Once
	observeDial                    bool
	fail                           error
}

func (l *startupListener) Addr() net.Addr {
	if l.observeDial {
		l.dialOnce.Do(func() { close(l.dial) })
	}
	return l.Listener.Addr()
}
func (l *startupListener) Accept() (net.Conn, error) {
	l.enterOnce.Do(func() {
		close(l.entered)
		select {
		case <-l.release:
		case <-l.closed:
		}
	})
	if l.fail != nil {
		return nil, l.fail
	}
	return l.Listener.Accept()
}

func (l *startupListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

type startupSignInResult struct {
	link string
	err  error
}

func startupSignInFixture(t *testing.T) (*Server, *startupListener) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &startupListener{Listener: ln, entered: make(chan struct{}), release: make(chan struct{}), dial: make(chan struct{}), closed: make(chan struct{})}
	s, err := Listen(Config{Local: &Local{Listen: "127.0.0.1:0", URL: "http://localhost:17466"}, Bind: func(string, string) (net.Listener, error) { return l, nil }}, only(noAPI{}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		ln.Close()
		t.Fatal(err)
	}
	l.observeDial = true
	t.Cleanup(func() { s.Close() })
	return s, l
}

func startupResult(t *testing.T, result <-chan startupSignInResult) startupSignInResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in did not finish")
		return startupSignInResult{}
	}
}

func TestStartupSignInWaitsForActualLocalAccept(t *testing.T) {
	for _, way := range []control.Way{"", control.WayLocal} {
		t.Run(string(way), func(t *testing.T) {
			s, l := startupSignInFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan startupSignInResult, 1)
			go func() { link, err := s.NewReadyLink(ctx, "owner", way); result <- startupSignInResult{link, err} }()
			// The control request arrives before the dashboard Serve goroutine.
			select {
			case <-l.dial:
			case got := <-result:
				t.Fatalf("sign-in returned before Serve: link=%t err=%v", got.link != "", got.err)
			case <-time.After(5 * time.Second):
				t.Fatal("sign-in did not wait for startup")
			}
			done := make(chan error, 1)
			go func() { done <- s.Serve(ctx) }()
			<-l.entered
			// Merely entering Accept is not permission to mint a link.
			s.mu.Lock()
			count := len(s.links)
			s.mu.Unlock()
			close(l.release)
			t.Cleanup(func() { s.Close(); <-done })
			if count != 0 {
				t.Fatal("unaccepted listener minted a link")
			}
			got := startupResult(t, result)
			if got.err != nil || got.link == "" {
				t.Fatalf("startup sign-in failed: %v", got.err)
			}
			if !strings.HasPrefix(got.link, "http://localhost:17466/signin#t=") {
				t.Fatal("link lost its configured forwarding URL")
			}
			u, _ := url.Parse(got.link)
			token := strings.TrimPrefix(u.Fragment, "t=")
			for _, r := range []req{
				{path: SessionPath, auth: "Link " + token, host: "foreign.example"},
				{path: SessionPath, auth: "Link " + token, origin: "https://foreign.example"},
			} {
				if a := do(t, s, r); a.StatusCode != http.StatusForbidden {
					t.Fatalf("authority check returned %d", a.StatusCode)
				}
			}
			if a := do(t, s, req{path: SessionPath}); a.StatusCode != http.StatusUnauthorized {
				t.Fatalf("missing link authorization returned %d", a.StatusCode)
			}
			if a := do(t, s, req{path: SessionPath, auth: "Link " + token}); a.StatusCode != http.StatusOK {
				t.Fatalf("ready link was unusable: %d", a.StatusCode)
			}
		})
	}
}

func TestStartupSignInRefusesFailedOrStoppedListener(t *testing.T) {
	for _, stop := range []string{"accept failure", "cancel", "close"} {
		t.Run(stop, func(t *testing.T) {
			s, l := startupSignInFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.fail = errors.New("injected listener failure")
			done := make(chan error, 1)
			go func() { done <- s.Serve(ctx) }()
			<-l.entered
			result := make(chan startupSignInResult, 1)
			go func() {
				link, err := s.NewReadyLink(ctx, "owner", control.WayLocal)
				result <- startupSignInResult{link, err}
			}()
			select {
			case <-l.dial:
			case got := <-result:
				close(l.release)
				s.Close()
				<-done
				t.Fatalf("sign-in completed before Accept resolved: link=%t err=%v", got.link != "", got.err)
			case <-time.After(5 * time.Second):
				close(l.release)
				s.Close()
				<-done
				t.Fatal("sign-in did not reach readiness wait")
			}
			switch stop {
			case "cancel":
				cancel()
			case "close":
				s.Close()
			}
			close(l.release)
			got := startupResult(t, result)
			s.Close()
			if err := <-done; stop == "accept failure" && !errors.Is(err, l.fail) {
				t.Fatalf("Serve error=%v", err)
			}
			if got.err == nil || got.link != "" {
				t.Fatal("refused listener produced a link")
			}
			s.mu.Lock()
			count := len(s.links)
			s.mu.Unlock()
			if count != 0 {
				t.Fatal("refused listener retained a usable token")
			}
		})
	}
}

func TestStartupSignInUnservedListenerCanBeCanceled(t *testing.T) {
	s, l := startupSignInFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan startupSignInResult, 1)
	go func() {
		link, err := s.NewReadyLink(ctx, "owner", "")
		result <- startupSignInResult{link, err}
	}()
	select {
	case <-l.dial:
	case got := <-result:
		t.Fatalf("sign-in did not wait for startup: %v", got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in did not reach readiness wait")
	}
	cancel()
	got := startupResult(t, result)
	if got.err == nil || got.link != "" || len(s.links) != 0 {
		t.Fatal("bound but unserved listener minted a link")
	}
}

func startupMemberFixture(t *testing.T) (*Server, *startupListener, control.DashboardGrant) {
	t.Helper()
	s, l := startupSignInFixture(t)
	s.MemberFor = func(context.Context, control.DashboardGrant, control.Way) (control.API, bool) { return noAPI{}, true }
	return s, l, control.DashboardGrant{Requester: "member", Scope: "scope-one", Route: string(control.WayLocal)}
}

func TestStartupMemberSignInWaitsForActualLocalAccept(t *testing.T) {
	s, l, g := startupMemberFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan startupSignInResult, 1)
	go func() {
		link, err := s.NewMemberLink(ctx, g, control.WayLocal)
		result <- startupSignInResult{link, err}
	}()
	// The member's control request arrives before the dashboard Serve goroutine.
	select {
	case <-l.dial:
	case got := <-result:
		t.Fatalf("member sign-in returned before Serve: link=%t err=%v", got.link != "", got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("member sign-in did not wait for startup")
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	<-l.entered
	// Merely entering Accept is not permission to mint a link.
	s.mu.Lock()
	count := len(s.links)
	s.mu.Unlock()
	close(l.release)
	t.Cleanup(func() { s.Close(); <-done })
	if count != 0 {
		t.Fatal("unaccepted listener minted a member link")
	}
	got := startupResult(t, result)
	if got.err != nil || got.link == "" {
		t.Fatalf("startup member sign-in failed: %v", got.err)
	}
	if !strings.HasPrefix(got.link, "http://localhost:17466/signin#t=") {
		t.Fatal("member link lost its configured forwarding URL")
	}
	u, _ := url.Parse(got.link)
	token := strings.TrimPrefix(u.Fragment, "t=")
	if a := do(t, s, req{path: SessionPath, auth: "Link " + token}); a.StatusCode != http.StatusOK {
		t.Fatalf("ready member link was unusable: %d", a.StatusCode)
	}
}

func TestStartupMemberSignInRefusesFailedOrStoppedListener(t *testing.T) {
	for _, stop := range []string{"accept failure", "cancel", "close", "deadline"} {
		t.Run(stop, func(t *testing.T) {
			s, l, g := startupMemberFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reqCtx := ctx
			if stop == "deadline" {
				var cancelReq context.CancelFunc
				reqCtx, cancelReq = context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancelReq()
			}
			l.fail = errors.New("injected listener failure")
			done := make(chan error, 1)
			go func() { done <- s.Serve(ctx) }()
			<-l.entered
			result := make(chan startupSignInResult, 1)
			go func() {
				link, err := s.NewMemberLink(reqCtx, g, control.WayLocal)
				result <- startupSignInResult{link, err}
			}()
			select {
			case <-l.dial:
			case got := <-result:
				close(l.release)
				s.Close()
				<-done
				t.Fatalf("member sign-in completed before Accept resolved: link=%t err=%v", got.link != "", got.err)
			case <-time.After(5 * time.Second):
				close(l.release)
				s.Close()
				<-done
				t.Fatal("member sign-in did not reach readiness wait")
			}
			switch stop {
			case "cancel":
				cancel()
			case "close":
				s.Close()
			case "deadline":
				// The bounded wait ends while Accept is still held.
				got := startupResult(t, result)
				close(l.release)
				s.Close()
				<-done
				if got.err == nil || got.link != "" || len(s.links) != 0 {
					t.Fatal("timed-out member sign-in produced a link")
				}
				return
			}
			close(l.release)
			got := startupResult(t, result)
			s.Close()
			if err := <-done; stop == "accept failure" && !errors.Is(err, l.fail) {
				t.Fatalf("Serve error=%v", err)
			}
			if got.err == nil || got.link != "" {
				t.Fatal("refused listener produced a member link")
			}
			s.mu.Lock()
			count := len(s.links)
			s.mu.Unlock()
			if count != 0 {
				t.Fatal("refused listener retained a usable member token")
			}
		})
	}
}
