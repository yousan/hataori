package dashboard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type startupStatusResult struct {
	status control.DashboardSetupStatus
	err    error
}

// unservedMemberFixture is an approved member request on way whose dashboard
// has bound its listeners but not started serving them, as right after a
// daemon start. waiting is closed once a request-resume reaches the wait for
// the listener; the dashboard is served by the returned function.
func unservedMemberFixture(t *testing.T, way control.Way, local net.Listener, webBase context.Context) (f *memberBrowserFixture, waiting <-chan struct{}) {
	t.Helper()
	f = newMemberBrowserFixture(t)
	if way == control.WayWeb {
		p, e := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpDashboardRequest}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "request", Key: "web-startup", Scope: "scope-one", Route: "web"})
		if e != nil {
			t.Fatal(e)
		}
		f.p = p
		row, e := f.service.Store.AccessRequest(context.Background(), p.Reference)
		if e != nil {
			t.Fatal(e)
		}
		f.g = control.DashboardGrant{Instance: row.Instance, Reference: row.Reference, Version: row.Version, Requester: row.Requester, Identity: row.Identity, Scope: row.Scope, Route: row.Route}
	}
	f.decide(t, "approve")
	if local == nil {
		var e error
		if local, e = net.Listen("tcp", "127.0.0.1:0"); e != nil {
			t.Fatal(e)
		}
	}
	web, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		local.Close()
		t.Fatal(e)
	}
	s := f.s
	s.local.ln, s.web.ln = local, web
	s.local.srv = &http.Server{Handler: s.handler(s.local)}
	s.web.srv = &http.Server{Handler: s.handler(s.web)}
	if webBase != nil {
		// Hold the web serve goroutine before its accept loop.
		s.web.srv.BaseContext = func(net.Listener) context.Context { <-webBase.Done(); return context.Background() }
	}
	s.serving, s.webServing, s.localAccepted = false, false, nil
	s.closing = make(chan struct{})
	s.requestContext, s.cancelRequests = context.WithCancel(context.Background())
	t.Cleanup(func() { s.Close() })
	reached := make(chan struct{})
	var once sync.Once
	f.service.GrantWait = func(ctx context.Context, way control.Way) bool {
		once.Do(func() { close(reached) })
		return s.WaitMemberReady(ctx, way)
	}
	return f, reached
}

// resumeAndLink asks, as the approved member, for a request-resume status and
// a personal link on way at the same time.
func (f *memberBrowserFixture) resumeAndLink(ctx context.Context, way control.Way) (<-chan startupStatusResult, <-chan startupSignInResult) {
	statuses := make(chan startupStatusResult, 1)
	links := make(chan startupSignInResult, 1)
	g := f.g
	go func() {
		link, err := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpSignIn, DashboardGrant: &g}).SignInLink(ctx, way)
		links <- startupSignInResult{link, err}
	}()
	go func() {
		st, err := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpDashboardRequest}).DashboardSetup(ctx, control.DashboardSetupRequest{Action: "request-resume", Reference: f.p.Reference})
		statuses <- startupStatusResult{st, err}
	}()
	return statuses, links
}

func startupStatus(t *testing.T, statuses <-chan startupStatusResult) startupStatusResult {
	t.Helper()
	select {
	case got := <-statuses:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("request-resume did not finish")
		return startupStatusResult{}
	}
}

func TestMemberRequestResumeBeforeServeWaitsForTheListener(t *testing.T) {
	for _, way := range []control.Way{control.WayLocal, control.WayWeb} {
		t.Run(string(way), func(t *testing.T) {
			f, waiting := unservedMemberFixture(t, way, nil, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			statuses, links := f.resumeAndLink(ctx, way)
			// Both requests arrive before the dashboard's serve goroutine.
			select {
			case <-waiting:
			case got := <-statuses:
				t.Fatalf("request-resume answered before Serve: ready=%t message=%q err=%v", got.status.Ready, got.status.Message, got.err)
			case <-time.After(5 * time.Second):
				t.Fatal("request-resume did not wait for the listener")
			}
			select {
			case got := <-links:
				t.Fatalf("member link returned before Serve: link=%t err=%v", got.link != "", got.err)
			default:
			}
			done := make(chan error, 1)
			go func() { done <- f.s.Serve(ctx) }()
			t.Cleanup(func() { f.s.Close(); <-done })
			st := startupStatus(t, statuses)
			if st.err != nil || !st.status.Granted || !st.status.Ready || st.status.Grant == nil || strings.Contains(st.status.Message, "not observed serving") {
				t.Fatalf("request-resume after startup: granted=%t ready=%t message=%q err=%v", st.status.Granted, st.status.Ready, st.status.Message, st.err)
			}
			got := startupResult(t, links)
			if got.err != nil || got.link == "" {
				t.Fatalf("startup member link failed: %v", got.err)
			}
			l, _ := f.s.listenerOf(way)
			if !strings.HasPrefix(got.link, l.base.String()+SignInPath+"#t=") {
				t.Fatal("member link names another listener")
			}
			u, _ := url.Parse(got.link)
			if w := f.request(SessionPath, "GET", "Link", strings.TrimPrefix(u.Fragment, "t="), "", l); w.Code != http.StatusOK {
				t.Fatalf("startup member link was unusable: %d", w.Code)
			}
		})
	}
}

func TestMemberRequestResumeBeforeServeRefusesWithoutServing(t *testing.T) {
	for _, way := range []control.Way{control.WayLocal, control.WayWeb} {
		for _, stop := range []string{"listener failure", "cancel", "close", "deadline"} {
			t.Run(string(way)+"/"+stop, func(t *testing.T) {
				var local net.Listener
				var held *startupListener
				webHold, releaseWeb := context.WithCancel(context.Background())
				defer releaseWeb()
				if stop == "listener failure" {
					ln, e := net.Listen("tcp", "127.0.0.1:0")
					if e != nil {
						t.Fatal(e)
					}
					held = &startupListener{Listener: ln, entered: make(chan struct{}), release: make(chan struct{}), dial: make(chan struct{}), closed: make(chan struct{}), fail: errors.New("injected listener failure")}
					local = held
				}
				f, waiting := unservedMemberFixture(t, way, local, webHold)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				reqCtx := ctx
				if stop == "deadline" {
					var cancelReq context.CancelFunc
					reqCtx, cancelReq = context.WithTimeout(ctx, 50*time.Millisecond)
					defer cancelReq()
				}
				statuses, links := f.resumeAndLink(reqCtx, way)
				select {
				case <-waiting:
				case got := <-statuses:
					t.Fatalf("request-resume answered before waiting: ready=%t err=%v", got.status.Ready, got.err)
				case <-time.After(5 * time.Second):
					t.Fatal("request-resume did not wait for the listener")
				}
				done := make(chan error, 1)
				switch stop {
				case "listener failure":
					// The loopback listener fails while the web loop has not
					// started: one failing listener stops the dashboard.
					go func() { done <- f.s.Serve(ctx) }()
					<-held.entered
					close(held.release)
					defer func() {
						releaseWeb()
						if e := <-done; !errors.Is(e, held.fail) {
							t.Errorf("Serve error=%v", e)
						}
					}()
				case "cancel":
					cancel()
				case "close":
					f.s.Close()
				}
				st := startupStatus(t, statuses)
				got := startupResult(t, links)
				if st.err == nil && st.status.Ready {
					t.Fatal("request-resume reported a listener that never served as ready")
				}
				if st.err == nil && (!st.status.Granted || !strings.Contains(st.status.Message, "not observed serving")) {
					t.Fatalf("refused request-resume lost its approval or reason: %q", st.status.Message)
				}
				if got.err == nil || got.link != "" {
					t.Fatal("refused member request produced a link")
				}
				f.s.mu.Lock()
				count := len(f.s.links)
				f.s.mu.Unlock()
				if count != 0 {
					t.Fatal("refused member request retained a usable token")
				}
			})
		}
	}
}
