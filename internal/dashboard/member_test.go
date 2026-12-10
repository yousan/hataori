package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
)

const memberFixtureSource = `{"owner":"ada","people":[{"name":"ada","ids":["chat:owner-fixture"]},{"name":"grace","ids":["chat:member-fixture","chat:second-fixture"]}],"trigger":"!go","idle":"30m","scopes":[{"key":"scope-one","client":"chat","enabled":true,"people":["grace"]},{"key":"scope-other-private","client":"chat","enabled":true,"people":["grace"]}]}`

type memberBrowserFixture struct {
	s       *Server
	service *dashboardsetup.Service
	c       *core.Core
	data    []byte
	now     time.Time
	p       control.DashboardSetupStatus
	g       control.DashboardGrant
	root    string
}

func newMemberBrowserFixture(t *testing.T) *memberBrowserFixture {
	t.Helper()
	f := &memberBrowserFixture{data: []byte(memberFixtureSource), now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), root: t.TempDir()}
	if e := os.Mkdir(f.root+"/state", 0700); e != nil {
		t.Fatal(e)
	}
	st, e := store.Open(context.Background(), f.root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.service.Store.Close() })
	cfg, e := instance.ParseConfig(f.data)
	if e != nil {
		t.Fatal(e)
	}
	f.service = &dashboardsetup.Service{Store: st, Read: func() ([]byte, error) { return bytes.Clone(f.data), nil }, Now: func() time.Time { return f.now }}
	f.c = &core.Core{Setup: f.service, Store: st, People: cfg.People, Scopes: map[string]core.Scope{"scope-one": {Enabled: true, Owner: "chat"}, "scope-other-private": {Enabled: true, Owner: "chat"}}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	f.resetServer()
	f.p, e = f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpDashboardRequest}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "request", Key: "request-fixture", Scope: "scope-one"})
	if e != nil {
		t.Fatal(e)
	}
	row, e := st.AccessRequest(context.Background(), f.p.Reference)
	if e != nil {
		t.Fatal(e)
	}
	f.g = control.DashboardGrant{Instance: row.Instance, Reference: row.Reference, Version: row.Version, Requester: row.Requester, Identity: row.Identity, Scope: row.Scope, Route: row.Route}
	return f
}
func (f *memberBrowserFixture) resetServer() {
	local, _ := url.Parse("http://127.0.0.1:7466")
	web, _ := url.Parse("https://dashboard.example.test")
	f.s = &Server{now: func() time.Time { return f.now }, key: bytes.Repeat([]byte{7}, 32), links: map[[32]byte]link{}, linkTTL: DefaultLinkTTL, mux: http.NewServeMux(), requestContext: context.Background(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), serving: true, webServing: true}
	f.s.local = &listener{way: control.WayLocal, base: local, ttl: time.Hour}
	// This server models one that has already accepted a local connection.
	f.s.localAccepted = make(chan struct{})
	close(f.s.localAccepted)
	f.s.web = &listener{way: control.WayWeb, base: web, ttl: time.Hour}
	f.s.For = func(person string) (control.API, bool) {
		if person != "ada" {
			return nil, false
		}
		return f.c.As(control.Caller{Principal: "ada", May: control.OpRead, Scopes: []string{"scope-one", "scope-other-private"}}), true
	}
	f.s.MemberFor = func(ctx context.Context, g control.DashboardGrant, way control.Way) (control.API, bool) {
		if f.service.VerifyGrant(ctx, g, way) != nil {
			return nil, false
		}
		return f.c.As(control.Caller{Principal: control.Principal(g.Requester), Scopes: []string{g.Scope}, May: control.OpRead, Via: "dashboard"}), true
	}
	f.s.MayDecide = func(ctx context.Context, person string) bool {
		return f.service.Authorize(ctx, control.Caller{Principal: control.Principal(person)}) == nil
	}
	f.s.MemberDecision = func(ctx context.Context, person string, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
		return f.c.As(control.Caller{Principal: control.Principal(person), May: control.OpDashboardDecision}).DashboardSetup(ctx, r)
	}
	f.s.mux.HandleFunc("GET "+SessionPath, f.s.signIn)
	f.s.memberRoutes()
	f.s.routes()
	f.s.actRoutes()
	f.s.operateRoutes()
	f.c.SignIn = f.s
	f.service.GrantReady = f.s.MemberReady
}
func (f *memberBrowserFixture) decide(t *testing.T, action string) {
	t.Helper()
	_, e := f.c.As(control.Caller{From: "chat:owner-fixture", May: control.OpDashboardDecision}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action, Reference: f.p.Reference, Version: f.p.Version})
	if e != nil {
		t.Fatal(e)
	}
}
func (f *memberBrowserFixture) mint(t *testing.T) string {
	t.Helper()
	link, e := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpSignIn, DashboardGrant: &f.g}).SignInLink(context.Background(), control.WayLocal)
	if e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(link)
	if e != nil {
		t.Fatal("invalid private fixture link")
	}
	v, _ := url.ParseQuery(u.Fragment)
	return v.Get("t")
}
func (f *memberBrowserFixture) request(path, method, scheme, token, body string, l *listener) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, l.base.String()+path, strings.NewReader(body))
	r.Header.Set("Origin", l.base.String())
	if token != "" {
		r.Header.Set("Authorization", scheme+" "+token)
	}
	w := httptest.NewRecorder()
	f.s.handler(l).ServeHTTP(w, r)
	return w
}
func (f *memberBrowserFixture) exchange(t *testing.T, link string) string {
	t.Helper()
	w := f.request(SessionPath, "GET", "Link", link, "", f.s.local)
	if w.Code != 200 {
		t.Fatal("approved exchange failed")
	}
	var out signedIn
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Session == "" || out.Register != nil {
		t.Fatal("missing scoped session or unexpected passkey proof")
	}
	return out.Session
}
func TestMemberBrowserExactScopedSessionAndOwnerCapabilities(t *testing.T) {
	f := newMemberBrowserFixture(t)
	if _, e := f.s.NewMemberLink(context.Background(), f.g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("notice alone minted a link")
	}
	f.decide(t, "approve")
	link := f.mint(t)
	token := f.exchange(t, link)
	w := f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "scope-one") || strings.Contains(w.Body.String(), "scope-other-private") {
		t.Fatal("grant widened to another already-permitted scope")
	}
	for _, path := range []string{HostTerminalsPath, HostScreenPath, PasskeysPath, NativeIdentityPath} {
		if f.request(path, "GET", "Bearer", token, "", f.s.local).Code == 200 {
			t.Fatal("member acquired owner/private passkey endpoint")
		}
	}
	if _, ok := f.s.valid(token, f.s.local); ok {
		t.Fatal("member token became an ordinary owner/passkey session")
	}
	if _, ok := f.s.websocketSession(f.s.local, token); ok {
		t.Fatal("member acquired owner terminal WebSocket authority")
	}
	if f.request(SessionPath, "GET", "Link", link, "", f.s.local).Code != 401 {
		t.Fatal("link was not single use")
	}
	if f.request(ScopesPath, "GET", "Bearer", token, "", f.s.web).Code != 401 {
		t.Fatal("member session crossed listeners")
	}
	may := f.request(DashboardAccessPath, "GET", "Bearer", token, "", f.s.local)
	if may.Code != 200 || strings.Contains(may.Body.String(), "true") {
		t.Fatal("member saw owner decision controls")
	}
	body, _ := json.Marshal(control.DashboardSetupRequest{Action: "approve", Reference: f.p.Reference, Version: f.p.Version})
	if f.request(DashboardAccessPath, "POST", "Bearer", token, string(body), f.s.local).Code != 403 {
		t.Fatal("member submitted owner approval")
	}
	if _, e := f.service.Store.DB.Exec(`INSERT INTO threads(id,scope,key,title,repo,started_by,state,created_at,updated_at) VALUES(1,'scope-one','fixture','Fixture','project','grace','idle',0,0)`); e != nil {
		t.Fatal(e)
	}
	a, _ := f.s.MemberFor(context.Background(), f.g, control.WayLocal)
	if _, e := a.SignInLink(context.Background(), control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("browser member acquired control sign-in operation")
	}
	if _, e := a.HostTerminals(context.Background()); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("member acquired host terminal operation")
	}
	if _, e := a.AttachTerminal(context.Background(), 1); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("member acquired terminal input operation")
	}
}
func TestMemberBrowserRevocationCoversPendingLinkAndCurrentSession(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.decide(t, "approve")
	token := f.exchange(t, f.mint(t))
	pending := f.mint(t)
	f.decide(t, "revoke")
	if f.request(SessionPath, "GET", "Link", pending, "", f.s.local).Code != 401 {
		t.Fatal("revoked pending link exchanged")
	}
	if f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local).Code != 401 {
		t.Fatal("revoked current session retained access")
	}
	f.resetServer()
	if f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local).Code != 401 {
		t.Fatal("restart revived a revoked session")
	}
}
func TestMemberBrowserOutOfScopeStatusAndResumePreserveSessionAndPendingLink(t *testing.T) {
	for _, action := range []string{"request-status", "request-resume"} {
		t.Run(action, func(t *testing.T) {
			f := newMemberBrowserFixture(t)
			f.decide(t, "approve")
			token := f.exchange(t, f.mint(t))
			pending := f.mint(t)
			outside := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-other-private"}, May: control.OpDashboardRequest})
			out, e := outside.DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action, Reference: f.p.Reference})
			if !errors.Is(e, control.ErrForbidden) || out.Reference != "" || out.Grant != nil {
				t.Fatal("another conversation used or disclosed the requested scope")
			}
			w := f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
			if w.Code != 200 || !strings.Contains(w.Body.String(), "scope-one") || strings.Contains(w.Body.String(), "scope-other-private") {
				t.Fatal("refused out-of-scope command invalidated or widened the existing session")
			}
			f.exchange(t, pending)
		})
	}
}

func TestMemberBrowserScopeRemovalAtExchangeAndAfterAuthentication(t *testing.T) {
	for _, stage := range []string{"exchange", "session"} {
		t.Run(stage, func(t *testing.T) {
			f := newMemberBrowserFixture(t)
			f.decide(t, "approve")
			pending := f.mint(t)
			var token string
			if stage == "session" {
				token = f.exchange(t, pending)
			}
			f.data = bytes.Replace(f.data, []byte(`"people":["grace"]`), []byte(`"people":[]`), 1)
			if stage == "exchange" {
				if f.request(SessionPath, "GET", "Link", pending, "", f.s.local).Code != 401 {
					t.Fatal("removed scope exchanged")
				}
			} else if f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local).Code != 401 {
				t.Fatal("removed scope kept authenticated session")
			}
			f.data = []byte(memberFixtureSource)
			if f.service.VerifyGrant(context.Background(), f.g, control.WayLocal) == nil {
				t.Fatal("restored config revived removed approval")
			}
		})
	}
}
func TestMemberBrowserExpiryReadinessAndRestart(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.decide(t, "approve")
	token := f.exchange(t, f.mint(t))
	f.resetServer()
	if f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local).Code != 200 {
		t.Fatal("valid scoped approval could not survive restart")
	}
	f.s.serving = false
	if _, e := f.s.NewMemberLink(context.Background(), f.g, control.WayLocal); e == nil {
		t.Fatal("bound but unserved listener minted")
	}
	f.s.serving = true
	old := f.mint(t)
	f.now = f.now.Add(DefaultLinkTTL)
	if f.request(SessionPath, "GET", "Link", old, "", f.s.local).Code != 401 {
		t.Fatal("expired link exchanged")
	}
	wrong := f.mint(t)
	if f.request(SessionPath, "GET", "Link", wrong, "", f.s.web).Code != 401 || f.request(SessionPath, "GET", "Link", wrong, "", f.s.local).Code != 401 {
		t.Fatal("wrong-listener presentation did not consume link")
	}
	pending := f.mint(t)
	f.s.serving = false
	if f.request(SessionPath, "GET", "Link", pending, "", f.s.local).Code != 401 {
		t.Fatal("listener stopped between mint and exchange")
	}
}
func TestMemberBrowserOwnerSettingsUsesExactDecisionOperation(t *testing.T) {
	f := newMemberBrowserFixture(t)
	token, e := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"request-review", "approve", "approve", "revoke", "revoke"} {
		body, _ := json.Marshal(control.DashboardSetupRequest{Action: action, Reference: f.p.Reference, Version: f.p.Version})
		w := f.request(DashboardAccessPath, "POST", "Bearer", token, string(body), f.s.local)
		if w.Code != 200 {
			t.Fatal("owner setting did not share exact decision operation")
		}
	}
	body, _ := json.Marshal(control.DashboardSetupRequest{Action: "approve", Reference: f.p.Reference, Version: f.p.Version})
	if f.request(DashboardAccessPath, "POST", "Bearer", token, string(body), f.s.local).Code != 403 {
		t.Fatal("settings replay reactivated revoked approval")
	}
}

func TestMemberBrowserSameNamedIdentityAndOtherInstanceCannotUseGrant(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.decide(t, "approve")
	if _, e := f.c.As(control.Caller{From: "chat:second-fixture", Scopes: []string{"scope-one"}, May: control.OpSignIn, DashboardGrant: &f.g}).SignInLink(context.Background(), control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("second mapped identity borrowed approved intent")
	}
	token := f.exchange(t, f.mint(t))
	other := newMemberBrowserFixture(t)
	if other.request(ScopesPath, "GET", "Bearer", token, "", other.s.local).Code != 401 {
		t.Fatal("session descriptor crossed instance binding")
	}
	other.s.MemberFor = nil
	if _, e := other.s.NewMemberLink(context.Background(), f.g, control.WayLocal); e == nil {
		t.Fatal("default without grant callback enabled members")
	}
}

func TestMemberBrowserSettingsRetainsOriginHostAndNativeChecks(t *testing.T) {
	f := newMemberBrowserFixture(t)
	token, e := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if e != nil {
		t.Fatal(e)
	}
	body, _ := json.Marshal(control.DashboardSetupRequest{Action: "approve", Reference: f.p.Reference, Version: f.p.Version})
	for _, bad := range []string{"missing-origin", "foreign-origin", "foreign-host", "proxy-header"} {
		r := httptest.NewRequest("POST", f.s.local.base.String()+DashboardAccessPath, strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", f.s.local.base.String())
		switch bad {
		case "missing-origin":
			r.Header.Del("Origin")
		case "foreign-origin":
			r.Header.Set("Origin", "https://other.example.test")
		case "foreign-host":
			r.Host = "other.example.test"
		case "proxy-header":
			r.Header.Set("Forwarded", "for=fixture")
		}
		w := httptest.NewRecorder()
		f.s.handler(f.s.local).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("settings weakened existing Host/Origin/proxy boundary")
		}
	}
	l := &listener{native: &Native{Person: "ada"}, way: NativeWay}
	r := httptest.NewRequest("POST", "http://instance"+DashboardAccessPath, strings.NewReader(string(body)))
	r.Header.Set("Origin", NativeOrigin)
	w := httptest.NewRecorder()
	f.s.handler(l).ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("new browser settings crossed native route boundary")
	}
	row, e := f.service.Store.AccessRequest(context.Background(), f.p.Reference)
	if e != nil || row.Decision != "pending" {
		t.Fatal("refused request changed decision")
	}
}

func TestMemberBrowserWebReadinessRequiresAnObservedAcceptLoop(t *testing.T) {
	ln := &setupMemoryListener{accepted: make(chan struct{}), closed: make(chan struct{})}
	u, _ := url.Parse("https://dashboard.example.test")
	s := &Server{web: &listener{way: control.WayWeb, ln: ln, base: u, srv: &http.Server{}}, closing: make(chan struct{}), cancelRequests: func() {}, now: time.Now, linkTTL: time.Minute, key: bytes.Repeat([]byte{7}, 32), links: map[[32]byte]link{}}
	s.MemberFor = func(context.Context, control.DashboardGrant, control.Way) (control.API, bool) { return noAPI{}, true }
	g := control.DashboardGrant{Requester: "member", Route: "web"}
	if s.MemberReady(control.WayWeb) {
		t.Fatal("merely bound web listener reported serving")
	}
	// A member link waits, bounded, for the web listener to serve.
	waitCtx, stopWait := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stopWait()
	if _, e := s.NewMemberLink(waitCtx, g, control.WayWeb); e == nil {
		t.Fatal("unserved web listener minted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	select {
	case <-ln.accepted:
	case <-time.After(time.Second):
		t.Fatal("fake accept loop did not start")
	}
	if !s.MemberReady(control.WayWeb) {
		t.Fatal("observed web accept loop was not ready")
	}
	if _, e := s.NewMemberLink(context.Background(), g, control.WayWeb); e != nil {
		t.Fatal(e)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fake serving did not stop")
	}
	if s.MemberReady(control.WayWeb) {
		t.Fatal("stopped web listener reported ready")
	}
}

func TestMemberBrowserWebApprovalHasItsOwnListenerBoundSession(t *testing.T) {
	f := newMemberBrowserFixture(t)
	p, e := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpDashboardRequest}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "request", Key: "web-intent", Scope: "scope-one", Route: "web"})
	if e != nil {
		t.Fatal(e)
	}
	f.p = p
	row, e := f.service.Store.AccessRequest(context.Background(), p.Reference)
	if e != nil {
		t.Fatal(e)
	}
	f.g = control.DashboardGrant{Instance: row.Instance, Reference: row.Reference, Version: row.Version, Requester: row.Requester, Identity: row.Identity, Scope: row.Scope, Route: row.Route}
	f.decide(t, "approve")
	link, e := f.c.As(control.Caller{From: "chat:member-fixture", Scopes: []string{"scope-one"}, May: control.OpSignIn, DashboardGrant: &f.g}).SignInLink(context.Background(), control.WayWeb)
	if e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(link)
	if e != nil || u.Scheme != "https" || u.Host != f.s.web.base.Host {
		t.Fatal("web grant chose a wrong listener URL")
	}
	v, _ := url.ParseQuery(u.Fragment)
	w := f.request(SessionPath, "GET", "Link", v.Get("t"), "", f.s.web)
	var out signedIn
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Session == "" || out.Register != nil {
		t.Fatal("web grant lost scoped session or acquired passkey proof")
	}
	if f.request(ScopesPath, "GET", "Bearer", out.Session, "", f.s.web).Code != 200 || f.request(ScopesPath, "GET", "Bearer", out.Session, "", f.s.local).Code != 401 {
		t.Fatal("web member session was not listener bound")
	}
}
