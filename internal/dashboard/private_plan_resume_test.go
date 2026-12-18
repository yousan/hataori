package dashboard

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/dashboardplan"
	"github.com/yousan/hataori/internal/instance"
)

// These tests compose the shipped route-plan repository with the shipped
// listener checker. The composition lives only here: nothing in setup, the
// control socket or link issuance calls it. Inputs are normalized policy
// fixtures, not captured service output. The listeners are the in-memory
// fixtures of private_url_test.go: no socket is bound, no name is resolved
// and no supplied URL is contacted.

// privatePlanSource is the configuration a plan is made from. The stale
// variant differs in one non-route field, so only freshness can refuse it.
const (
	privatePlanSource      = `{"owner":"private-owner","trigger":"!go","idle":"30m","scopes":[{"key":"c1","client":"chat","enabled":true,"model":"m","effort":"high","posters":["hook-1"]}],"drivers":{"chat":{"credential":"source-secret-sentinel"}}}`
	privatePlanStaleSource = `{"owner":"private-owner","trigger":"!go","idle":"45m","scopes":[{"key":"c1","client":"chat","enabled":true,"model":"m","effort":"high","posters":["hook-1"]}],"drivers":{"chat":{"credential":"source-secret-sentinel"}}}`
)

var errPrivatePlanInactive = errors.New("route plan is cancelled or expired")

// privatePlanResume reports whether a reopened plan may be called ready in
// this test: an exact Load at the requested revision against fresh source
// bytes, a still-active request, and a match against the selected listener
// as it is served now. A ready result is never stored, grants nothing and
// changes no listener. The without* switches remove one guard each; only the
// named negative controls set them, to show that guard is what refuses.
type privatePlanResume struct {
	plans  *dashboardplan.Repository
	server *Server

	withoutLoad, withoutState, withoutListener bool
}

type privatePlanResumeRequest struct {
	binding  dashboardplan.Binding
	id       string
	revision uint64
	source   []byte
	now      time.Time
	// Listener-side facts the owner declared for the route.
	forwardTo, proxy string
	// remembered is what the caller saw before the repository was reopened.
	// Only the withoutLoad ablation trusts it, paired with metadata Status.
	remembered dashboardplan.Request
}

func (c privatePlanResume) ready(r privatePlanResumeRequest) (dashboardplan.Request, error) {
	var p dashboardplan.Request
	if c.withoutLoad {
		// The regression: metadata stands in for the exact, fresh Load.
		st, err := c.plans.Status(r.binding, r.id, r.now)
		if err != nil {
			return dashboardplan.Request{}, err
		}
		p = r.remembered
		p.State = st.State
	} else {
		var err error
		if p, err = c.plans.Load(r.binding, r.id, r.revision, r.source, r.now); err != nil {
			return dashboardplan.Request{}, err
		}
	}
	if !c.withoutState && p.State != dashboardplan.Unverified {
		return dashboardplan.Request{}, errPrivatePlanInactive
	}
	if p.Plan.Status != instance.RemotePlanUnverified {
		return dashboardplan.Request{}, errors.New("route plan claims to be verified")
	}
	if !c.withoutListener {
		if err := c.server.CheckPrivateURL(privatePlanRoute(p.Plan.Choice, r.forwardTo, r.proxy)); err != nil {
			return dashboardplan.Request{}, err
		}
	}
	return p, nil
}

// privatePlanRoute maps a planned choice to the listener it names. An
// unknown route selects no listener, which CheckPrivateURL refuses.
func privatePlanRoute(c instance.RemoteDashboardChoice, forwardTo, proxy string) PrivateURLRoute {
	route := PrivateURLRoute{URL: c.URL, Device: c.Device, Proxy: proxy}
	switch c.Route {
	case instance.RemoteRouteSSH:
		route.Way, route.ForwardTo = control.WayLocal, forwardTo
	case instance.RemoteRouteVPN, instance.RemoteRouteHTTPS:
		route.Way = control.WayWeb
	}
	return route
}

var (
	privatePlanWeb = instance.RemoteDashboardChoice{Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: "https://dashboard.example.test"}
	privatePlanSSH = instance.RemoteDashboardChoice{Route: instance.RemoteRouteSSH, Device: instance.RemoteDeviceComputer, URL: "http://localhost:9000"}
)

// privatePlanStore is one isolated repository holding one saved plan. It is
// created, saved to, closed and reopened with Open before any test reads it.
type privatePlanStore struct {
	t       *testing.T
	dir     string
	repo    *dashboardplan.Repository
	binding dashboardplan.Binding
	id      string
	now     time.Time
	expires time.Time
	saved   dashboardplan.Request
	// resumed is the repository's files just before the last resume.
	resumed map[string][]byte
}

func newPrivatePlanStore(t *testing.T, choice instance.RemoteDashboardChoice) *privatePlanStore {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	st := &privatePlanStore{
		t: t, dir: dir,
		binding: dashboardplan.Binding{Instance: strings.Repeat("1", 64), Scope: strings.Repeat("2", 64), Requester: strings.Repeat("3", 64)},
		id:      strings.Repeat("a", 32),
		now:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	st.expires = st.now.Add(time.Hour)
	plan, err := instance.PlanRemoteDashboard([]byte(privatePlanSource), choice)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := dashboardplan.Create(dir, st.binding.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if st.saved, err = repo.Save(st.binding, st.id, 0, []byte(privatePlanSource), plan, st.expires, st.now); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	if st.repo, err = dashboardplan.Open(dir, st.binding.Instance); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.repo.Close() })
	return st
}

// request asks for the saved revision with the saved source bytes.
func (st *privatePlanStore) request(forwardTo, proxy string) privatePlanResumeRequest {
	return privatePlanResumeRequest{binding: st.binding, id: st.id, revision: st.saved.Revision, source: []byte(privatePlanSource), now: st.now, forwardTo: forwardTo, proxy: proxy, remembered: st.saved}
}

// files snapshots every file of the repository directory.
func (st *privatePlanStore) files() map[string][]byte {
	st.t.Helper()
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		st.t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(st.dir, e.Name()))
		if err != nil {
			st.t.Fatal(err)
		}
		out[e.Name()] = b
	}
	return out
}

func (st *privatePlanStore) status() dashboardplan.Status {
	st.t.Helper()
	s, err := st.repo.Status(st.binding, st.id, st.now)
	if err != nil {
		st.t.Fatal(err)
	}
	return s
}

// privatePlanListener is a disposable listener fixture plus the route facts
// the owner declared for it.
type privatePlanListener struct {
	local *Local
	web   *Web
	ip    string // bound IP of the memory listener; 127.0.0.1 when empty
	// unserved leaves the listener bound but out of its accept loop; stopped
	// serves it and then closes the server.
	unserved, stopped bool
	forwardTo, proxy  string
}

func (l privatePlanListener) start(t *testing.T) *Server {
	t.Helper()
	var ip []string
	if l.ip != "" {
		ip = []string{l.ip}
	}
	s, serve := privateURLFixture(t, l.local, l.web, ip...)
	if !l.unserved {
		serve()
	}
	if l.stopped {
		s.Close()
	}
	return s
}

func privatePlanWebListener(url string) *Web {
	return &Web{Listen: "127.0.0.1:0", URL: url, TLS: &tls.Certificate{}}
}

// The listener every request-side case resumes against: compatible with the
// saved web plan, served directly with TLS.
var privatePlanServed = privatePlanListener{web: privatePlanWebListener(privatePlanWeb.URL)}

// privatePlanNetwork is what a resume must leave untouched on the server:
// the selected listeners' policy and bound address, and issued access.
type privatePlanNetwork struct {
	localURL, webURL, localAddr, webAddr, webProxy string
}

func privatePlanNetworkOf(s *Server) privatePlanNetwork {
	n := privatePlanNetwork{localURL: s.URL(control.WayLocal), webURL: s.URL(control.WayWeb)}
	if s.local != nil {
		n.localAddr = s.local.ln.Addr().String()
	}
	if s.web != nil {
		n.webAddr = s.web.ln.Addr().String()
		n.webProxy = s.web.proxy.String()
	}
	return n
}

func checkPrivatePlanIssuedNothing(t *testing.T, s *Server, before privatePlanNetwork) {
	t.Helper()
	if len(s.links) != 0 || len(s.grants) != 0 {
		t.Fatal("resuming a route plan minted a link or grant")
	}
	if after := privatePlanNetworkOf(s); after != before {
		t.Fatalf("resuming a route plan changed listener configuration: %+v -> %+v", before, after)
	}
}

func TestPrivatePlanResumeReopenedExactPlan(t *testing.T) {
	for _, tc := range []struct {
		name     string
		choice   instance.RemoteDashboardChoice
		listener privatePlanListener
	}{
		{"web TLS", privatePlanWeb, privatePlanServed},
		{"web behind proxy", privatePlanWeb, privatePlanListener{web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL, Proxy: "127.0.0.1"}, proxy: "127.0.0.1"}},
		{"ssh forward", privatePlanSSH, privatePlanListener{local: &Local{Listen: "127.0.0.1:0"}, forwardTo: "127.0.0.1:7466"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newPrivatePlanStore(t, tc.choice)
			if st.saved.State != dashboardplan.Unverified || st.saved.Plan.Status != instance.RemotePlanUnverified || st.saved.Revision != 1 {
				t.Fatalf("saved plan is not a fresh unverified request: %+v", st.saved)
			}
			before := st.files()
			s := tc.listener.start(t)
			network := privatePlanNetworkOf(s)
			got, err := privatePlanResume{plans: st.repo, server: s}.ready(st.request(tc.listener.forwardTo, tc.listener.proxy))
			if err != nil {
				t.Fatalf("exact reopened plan against its current listener refused: %v", err)
			}
			if got != st.saved {
				t.Fatalf("reopened Load returned %+v, saved %+v", got, st.saved)
			}
			if got.State != dashboardplan.Unverified || got.Plan.Status != instance.RemotePlanUnverified {
				t.Fatal("a listener match turned the plan into something other than unverified")
			}
			// The match is not recorded: the stored request is byte for byte
			// what was saved, and its metadata still says unverified.
			if !maps.EqualFunc(before, st.files(), bytes.Equal) {
				t.Fatal("a ready result was written to the repository")
			}
			if s := st.status(); s.State != dashboardplan.Unverified || s.Revision != st.saved.Revision {
				t.Fatalf("status after a ready result: %+v", s)
			}
			checkPrivatePlanIssuedNothing(t, s, network)
		})
	}
}

// privatePlanCase is one way a resume must be refused. setup returns the
// request to resume after changing the repository the way the case needs.
type privatePlanCase struct {
	name     string
	choice   instance.RemoteDashboardChoice
	listener privatePlanListener
	setup    func(t *testing.T, st *privatePlanStore) privatePlanResumeRequest
	// wantState is the repository state the refusal must leave; empty
	// means the request stays unverified.
	wantState string
}

func runPrivatePlanRefusal(t *testing.T, tc privatePlanCase, c privatePlanResume) (dashboardplan.Request, *privatePlanStore, error) {
	t.Helper()
	choice := tc.choice
	if choice == (instance.RemoteDashboardChoice{}) {
		choice = privatePlanWeb
	}
	st := newPrivatePlanStore(t, choice)
	r := st.request(tc.listener.forwardTo, tc.listener.proxy)
	if tc.setup != nil {
		r = tc.setup(t, st)
	}
	s := tc.listener.start(t)
	network := privatePlanNetworkOf(s)
	c.plans, c.server = st.repo, s
	st.resumed = st.files()
	got, err := c.ready(r)
	checkPrivatePlanIssuedNothing(t, s, network)
	return got, st, err
}

// Request-side refusals: the repository no longer holds the exact, active
// request that was asked for. The listener is the compatible one throughout.
var privatePlanRequestCases = []privatePlanCase{
	{
		name: "stale config", listener: privatePlanServed, wantState: dashboardplan.Unverified,
		setup: func(t *testing.T, st *privatePlanStore) privatePlanResumeRequest {
			r := st.request("", "")
			r.source = []byte(privatePlanStaleSource)
			// Metadata alone looks resumable: it cannot see the stale source.
			if s := st.status(); s.State != dashboardplan.Unverified || s.Revision != r.revision {
				t.Fatalf("status of a stale-config request: %+v", s)
			}
			return r
		},
	},
	{
		name: "stale revision", listener: privatePlanServed, wantState: dashboardplan.Unverified,
		setup: func(t *testing.T, st *privatePlanStore) privatePlanResumeRequest {
			r := st.request("", "")
			// Another caller moved the request to a new route choice. The
			// old revision's URL still matches the listener.
			next, err := instance.PlanRemoteDashboard([]byte(privatePlanSource), instance.RemoteDashboardChoice{Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: "https://moved.example.test"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.repo.Save(st.binding, st.id, r.revision, []byte(privatePlanSource), next, st.expires, st.now); err != nil {
				t.Fatal(err)
			}
			return r
		},
	},
}

// State refusals: Load returns the request, but it is no longer active.
var privatePlanStateCases = []privatePlanCase{
	{
		name: "cancelled", listener: privatePlanServed, wantState: dashboardplan.Cancelled,
		setup: func(t *testing.T, st *privatePlanStore) privatePlanResumeRequest {
			r := st.request("", "")
			s, err := st.repo.Cancel(st.binding, st.id, r.revision, st.now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := (privatePlanResume{plans: st.repo, server: new(Server)}).ready(r); !errors.Is(err, dashboardplan.ErrConflict) {
				t.Fatalf("revision before cancellation: %v", err)
			}
			r.revision = s.Revision
			return r
		},
	},
	{
		name: "expired", listener: privatePlanServed, wantState: dashboardplan.Expired,
		setup: func(t *testing.T, st *privatePlanStore) privatePlanResumeRequest {
			r := st.request("", "")
			r.now = st.expires
			return r
		},
	},
}

// Listener-side refusals: the request is exact and active, but the selected
// listener is not served now as the plan and the declared facts need. Each
// case names the fixture with only its changed binding restored, which must
// be ready: the change, not some other difference, is what refuses it.
//
// CheckPrivateURL observes TLS only through the scheme and the proxy policy:
// a web listener serves HTTPS either with its own certificate (no proxy) or
// behind the declared proxy that terminates TLS. A listener with neither
// cannot be constructed (TestPrivatePlanResumeKeepsServingGuards).
var privatePlanListenerCases = []privatePlanListenerCase{
	{
		privatePlanCase{name: "unserved listener", listener: privatePlanListener{web: privatePlanWebListener(privatePlanWeb.URL), unserved: true}},
		privatePlanServed,
	},
	{
		privatePlanCase{name: "stopped listener", listener: privatePlanListener{web: privatePlanWebListener(privatePlanWeb.URL), stopped: true}},
		privatePlanServed,
	},
	{
		privatePlanCase{name: "changed Host", listener: privatePlanListener{web: privatePlanWebListener("https://other.example.test")}},
		privatePlanServed,
	},
	// The same name on another port is another origin. The listener's Host
	// policy is port-exact too, so its Host check refuses first; the serving
	// Origin guard is checked separately.
	{
		privatePlanCase{name: "changed Origin port", listener: privatePlanListener{web: privatePlanWebListener("https://dashboard.example.test:8443")}},
		privatePlanServed,
	},
	// TLS moved from the dashboard to a proxy the owner did not declare.
	{
		privatePlanCase{name: "TLS moved to a proxy", listener: privatePlanListener{web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL, Proxy: "127.0.0.1"}}},
		privatePlanServed,
	},
	// TLS moved from the declared proxy to the dashboard's own certificate.
	{
		privatePlanCase{name: "TLS moved off the proxy", listener: privatePlanListener{web: privatePlanWebListener(privatePlanWeb.URL), proxy: "127.0.0.1"}},
		privatePlanListener{web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL, Proxy: "127.0.0.1"}, proxy: "127.0.0.1"},
	},
	// The owner declared one proxy; the listener now trusts another.
	{
		privatePlanCase{name: "changed proxy", listener: privatePlanListener{web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL, Proxy: "127.0.0.2", TLS: &tls.Certificate{}}, proxy: "127.0.0.1"}},
		privatePlanListener{web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL, Proxy: "127.0.0.1", TLS: &tls.Certificate{}}, proxy: "127.0.0.1"},
	},
	{
		// Restored with the web listener alone: the memory fixture shares one
		// listener and one accept signal between the two ways.
		privatePlanCase{name: "no web listener", listener: privatePlanListener{local: &Local{Listen: "127.0.0.1:0"}}},
		privatePlanServed,
	},
	{
		privatePlanCase{name: "stopped ssh listener", choice: privatePlanSSH, listener: privatePlanListener{local: &Local{Listen: "127.0.0.1:0"}, stopped: true, forwardTo: "127.0.0.1:7466"}},
		privatePlanListener{local: &Local{Listen: "127.0.0.1:0"}, forwardTo: "127.0.0.1:7466"},
	},
	// The local listener moved to another loopback address than the forward.
	{
		privatePlanCase{name: "changed forward binding", choice: privatePlanSSH, listener: privatePlanListener{local: &Local{Listen: "[::1]:0"}, ip: "::1", forwardTo: "127.0.0.1:7466"}},
		privatePlanListener{local: &Local{Listen: "127.0.0.1:0"}, forwardTo: "127.0.0.1:7466"},
	},
}

type privatePlanListenerCase struct {
	privatePlanCase
	restored privatePlanListener
}

// checkPrivatePlanRefused requires a refusal that kept the stored history
// and did not reach for a fresh repository to get past it.
func checkPrivatePlanRefused(t *testing.T, tc privatePlanCase, c privatePlanResume) {
	t.Helper()
	got, st, err := runPrivatePlanRefusal(t, tc, c)
	if err == nil {
		t.Fatalf("%s: resumed as ready: %+v", tc.name, got)
	}
	before := st.files()
	status := st.status()
	want := tc.wantState
	if want == "" {
		want = dashboardplan.Unverified
	}
	// Only observing expiry may write during a refused resume.
	if want != dashboardplan.Expired && !maps.EqualFunc(st.resumed, before, bytes.Equal) {
		t.Fatalf("%s: the refused resume wrote to the repository", tc.name)
	}
	if status.State != want {
		t.Fatalf("%s: stored state %q, want %q", tc.name, status.State, want)
	}
	// The history of this request, and the capacity it uses, survive the
	// refusal: creating the ID again yields at most the identical creation
	// retry, never a fresh request, and the directory cannot be initialized
	// over it.
	plan, perr := instance.PlanRemoteDashboard([]byte(privatePlanSource), privatePlanWeb)
	if perr != nil {
		t.Fatal(perr)
	}
	if p, err := st.repo.Save(st.binding, st.id, 0, []byte(privatePlanSource), plan, st.expires, st.now); err == nil && (p.Revision != status.Revision || p.State != status.State) {
		t.Fatalf("%s: refused request ID was recreated: %+v", tc.name, p)
	} else if err != nil && !errors.Is(err, dashboardplan.ErrConflict) {
		t.Fatalf("%s: recreating the ID: %v", tc.name, err)
	}
	if err := st.repo.Close(); err != nil {
		t.Fatal(err)
	}
	if r, err := dashboardplan.Create(st.dir, st.binding.Instance); err == nil {
		r.Close()
		t.Fatalf("%s: repository was initialized over its history", tc.name)
	}
	reopened, err := dashboardplan.Open(st.dir, st.binding.Instance)
	if err != nil {
		t.Fatal(err)
	}
	st.repo = reopened
	if s := st.status(); s != status {
		t.Fatalf("%s: history changed across reopen: %+v -> %+v", tc.name, status, s)
	}
	if !maps.EqualFunc(before, st.files(), bytes.Equal) {
		t.Fatalf("%s: repository files changed after the refusal", tc.name)
	}
}

// checkPrivatePlanAblationReady is the negative control: with one guard
// removed, the case resumes as ready, so the guard is what refused it.
func checkPrivatePlanAblationReady(t *testing.T, tc privatePlanCase, c privatePlanResume) {
	t.Helper()
	if got, _, err := runPrivatePlanRefusal(t, tc, c); err != nil {
		t.Fatalf("%s: still refused with the guard removed (%v), so the case does not exercise it: %+v", tc.name, err, got)
	}
}

func TestPrivatePlanResumeRequiresExactLoad(t *testing.T) {
	for _, tc := range privatePlanRequestCases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runPrivatePlanRefusal(t, tc, privatePlanResume{})
			if !errors.Is(err, dashboardplan.ErrConflict) {
				t.Fatalf("exact Load did not refuse: %v", err)
			}
			checkPrivatePlanRefused(t, tc, privatePlanResume{})
		})
		t.Run(tc.name+"/negative control without Load", func(t *testing.T) {
			checkPrivatePlanAblationReady(t, tc, privatePlanResume{withoutLoad: true})
		})
	}
}

func TestPrivatePlanResumeRequiresActiveRequest(t *testing.T) {
	for _, tc := range privatePlanStateCases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runPrivatePlanRefusal(t, tc, privatePlanResume{})
			if !errors.Is(err, errPrivatePlanInactive) {
				t.Fatalf("inactive request was not refused by its state: %v", err)
			}
			checkPrivatePlanRefused(t, tc, privatePlanResume{})
		})
		t.Run(tc.name+"/negative control without state", func(t *testing.T) {
			checkPrivatePlanAblationReady(t, tc, privatePlanResume{withoutState: true})
		})
		// Metadata cannot revive it either: Status reports the same state.
		t.Run(tc.name+"/status substitute", func(t *testing.T) {
			if got, _, err := runPrivatePlanRefusal(t, tc, privatePlanResume{withoutLoad: true}); err == nil {
				t.Fatalf("status metadata resumed an inactive request: %+v", got)
			}
		})
	}
}

func TestPrivatePlanResumeRequiresCurrentListener(t *testing.T) {
	for _, tc := range privatePlanListenerCases {
		t.Run(tc.name, func(t *testing.T) {
			checkPrivatePlanRefused(t, tc.privatePlanCase, privatePlanResume{})
			// Metadata cannot stand in for listener evidence either.
			if got, _, err := runPrivatePlanRefusal(t, tc.privatePlanCase, privatePlanResume{withoutLoad: true}); err == nil {
				t.Fatalf("status metadata resumed against a mismatched listener: %+v", got)
			}
		})
		t.Run(tc.name+"/restored binding is ready", func(t *testing.T) {
			restored := tc.privatePlanCase
			restored.listener = tc.restored
			checkPrivatePlanAblationReady(t, restored, privatePlanResume{})
		})
		t.Run(tc.name+"/negative control without listener match", func(t *testing.T) {
			checkPrivatePlanAblationReady(t, tc.privatePlanCase, privatePlanResume{withoutListener: true})
		})
	}
}

// A ready result is not a substitute for the listener's own guards: the
// served handler still refuses a request with the plan's Host but another
// Origin, or another Host, and a web listener with neither TLS nor a proxy
// is never constructed, so it can never be the listener a plan matches.
func TestPrivatePlanResumeKeepsServingGuards(t *testing.T) {
	st := newPrivatePlanStore(t, privatePlanWeb)
	s := privatePlanServed.start(t)
	if _, err := (privatePlanResume{plans: st.repo, server: s}).ready(st.request("", "")); err != nil {
		t.Fatal(err)
	}
	serve := func(host, origin string) int {
		req := httptest.NewRequest("GET", privatePlanWeb.URL, nil)
		req.RemoteAddr = "127.0.0.1:9000"
		req.Host = host
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		s.handler(s.web).ServeHTTP(w, req)
		return w.Code
	}
	// Positive control: the plan's own origin reaches sign-in, not a session.
	if code := serve("dashboard.example.test", privatePlanWeb.URL); code != http.StatusUnauthorized {
		t.Fatalf("plan origin did not reach sign-in: %d", code)
	}
	for _, origin := range []string{"https://dashboard.example.test:8443", "http://dashboard.example.test", "https://other.example.test"} {
		if code := serve("dashboard.example.test", origin); code != http.StatusForbidden {
			t.Fatalf("Origin %s accepted after a ready result: %d", origin, code)
		}
	}
	if code := serve("other.example.test", privatePlanWeb.URL); code != http.StatusForbidden {
		t.Fatalf("foreign Host accepted after a ready result: %d", code)
	}
	if len(s.links) != 0 || len(s.grants) != 0 {
		t.Fatal("serving checks issued access")
	}

	bound := false
	_, err := Listen(Config{Web: &Web{Listen: "127.0.0.1:0", URL: privatePlanWeb.URL}, Bind: func(string, string) (net.Listener, error) {
		bound = true
		return nil, errors.New("not bound in this test")
	}}, func(string) (control.API, bool) { return nil, false }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || bound || !strings.Contains(err.Error(), "neither with TLS") {
		t.Fatalf("web listener without TLS or proxy was constructed (bound=%v): %v", bound, err)
	}
}
