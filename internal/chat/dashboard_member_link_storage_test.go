package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// These are typed API and delivery fakes, not captured service output. They
// exercise only the merged member-resume boundary, without a real listener.
type memberStorageAPI struct {
	status                   control.DashboardSetupStatus
	link, ownerLink, backend string
	linkError                bool
	requests                 []control.DashboardSetupRequest
	requesters, minters      []control.Caller
	ways                     []control.Way
}

type memberStorageCaller struct {
	control.API
	a      *memberStorageAPI
	caller control.Caller
}

func (c memberStorageCaller) DashboardSetup(_ context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	c.a.requests = append(c.a.requests, r)
	c.a.requesters = append(c.a.requesters, c.caller)
	return c.a.status, nil
}

func (c memberStorageCaller) SignInLink(_ context.Context, way control.Way) (string, error) {
	c.a.minters = append(c.a.minters, c.caller)
	c.a.ways = append(c.a.ways, way)
	if c.a.linkError {
		return "", errors.New(c.a.backend)
	}
	// An accidental owner-path fallback must be observable, not hidden by
	// a fake that always returns the member's link regardless of its caller.
	if c.caller.DashboardGrant == nil {
		return c.a.ownerLink, nil
	}
	return c.a.link, nil
}

type memberStorageDelivery struct {
	*fake.Driver
	direct   surface.Conversation
	mode     string
	backend  string
	attempts []surface.Message
}

func (d *memberStorageDelivery) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if conv != d.direct {
		return d.Driver.Post(ctx, conv, key, m)
	}
	d.attempts = append(d.attempts, m)
	if key != "" {
		return surface.MessageRef{}, errors.New("private delivery unexpectedly has a durable key")
	}
	// Adversarial synthetic errors echo both the attempted private content
	// and a backend secret. Unknown delivery really posts before failing.
	if d.mode == "refused" {
		return surface.MessageRef{}, fmt.Errorf("%w: %s %s", surface.ErrRefused, m.Text, d.backend)
	}
	ref, err := d.Driver.Post(ctx, conv, key, m)
	if err == nil && d.mode == "unknown" {
		return surface.MessageRef{}, fmt.Errorf("delivery result lost: %s %s", m.Text, d.backend)
	}
	return ref, err
}

// openMemberStorageFront mirrors openDurableFront, but sets the member
// directory, the ja scope, the delivery driver and the wrapped API before any
// goroutine starts: show and the login loop read them at start-up, so they
// are never changed on a running front.
func openMemberStorageFront(t *testing.T, root string, d *memberStorageDelivery, lb *logBuf, a *memberStorageAPI, instance, person string) (*front, func()) {
	t.Helper()
	st := openDisposableStore(t, root)
	lg := slog.New(slog.NewTextHandler(lb, nil))
	r := &starts{}
	dir := people.New([]people.Person{
		{Name: "owner", Language: "en", IDs: []string{"chat:" + owner}},
		{Name: "member", Language: person, IDs: []string{"chat:" + hook}},
	}, "owner", map[string][]string{channel: {"member"}})
	fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: dir, Log: lg, Language: instance,
		Outbox: &Outbox{Store: st, Client: "chat", Driver: d.Driver, People: testPeople(), Log: lg, Retry: 5 * time.Millisecond},
		Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "off": {}}}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: r, Workspaces: workspaces{},
		People: testPeople(),
		Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat", ShowIn: []string{"chat:c9"}}, "off": {Owner: "chat"}},
		Owners: map[string]control.ScopeOwner{"chat": fe}}
	fe.API = func(c2 control.Caller) control.API { return memberStorageCaller{API: c.As(c2), a: a, caller: c2} }
	withRelay(&fakeRelay{})(fe)
	f := &front{fe: fe, driver: d.Driver, runner: r, log: lb, core: c}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { fe.Outbox.Run(ctx); close(done) }()
	stopLoops := f.running(t)
	var once sync.Once
	closeFront := func() {
		once.Do(func() {
			stopLoops()
			cancel()
			<-done
			if err := st.Close(); err != nil {
				t.Errorf("closing the store: %v", redact(err, root))
			}
		})
	}
	t.Cleanup(closeFront)
	return f, closeFront
}

func memberStorageFixture(t *testing.T) (*memberStorageAPI, *memberStorageDelivery, map[string]string) {
	t.Helper()
	markers := map[string]string{
		"member-link": syntheticMarker(t, "MEMBERLINK"),
		"owner-link":  syntheticMarker(t, "OWNERLINK"),
		"backend":     syntheticMarker(t, "BACKEND"),
	}
	a := &memberStorageAPI{
		link:      "https://dashboard.example.test/signin#t=" + markers["member-link"],
		ownerLink: "https://dashboard.example.test/signin#t=" + markers["owner-link"],
		backend:   markers["backend"],
		status: control.DashboardSetupStatus{
			Reference: "member-ref", Version: "member-version", Scope: channel, Route: "web",
			State: "approved", Granted: true, Ready: true,
			Grant: &control.DashboardGrant{Instance: "fixture-instance", Reference: "member-ref", Version: "member-version", Scope: channel, Route: "web", Identity: "chat:" + hook},
		},
	}
	d := &memberStorageDelivery{Driver: fake.New(), backend: markers["backend"]}
	var err error
	d.direct, err = d.OpenDirect(context.Background(), hook)
	if err != nil {
		t.Fatal(err)
	}
	return a, d, markers
}

func observeMemberStorage(t *testing.T, boundary, root string, f *front, d *memberStorageDelivery, markers map[string]string, step *uint64) {
	t.Helper()
	// A fresh outbox barrier waits for every earlier public fallback, also
	// after reopening; reusing settled's fixed event would not prove that.
	*step++
	ev := uint64(1<<42) + *step
	if err := f.fe.Outbox.Write(context.Background(), row(ev, 0, chanConv, "marker")); err != nil {
		t.Fatal(redact(err, root))
	}
	waitFor(t, "the member storage barrier", func() bool {
		_, sent, err := f.fe.Outbox.Sent(context.Background(), ev, 0)
		return err == nil && sent
	})
	// The merged scanner checks every table (including events, outbox and
	// notices) and all regular files, including the live WAL and any journal.
	observeNoDurableMarkers(t, boundary, root, f.fe.Outbox.Store, f.log, markers)
	ownerDM, err := d.OpenDirect(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, conv := range []surface.Conversation{chanConv, ownerDM} {
		for _, call := range d.Calls(conv) {
			if hasMarker(call.Message.Text, markers) {
				t.Errorf("%s: a secret reached a public or owner conversation", boundary)
			}
		}
	}
}

func checkMemberStorageCalls(t *testing.T, a *memberStorageAPI, requests, links int) {
	t.Helper()
	if len(a.requests) != requests || len(a.minters) != links {
		t.Fatalf("setup calls=%d, link calls=%d; want %d, %d", len(a.requests), len(a.minters), requests, links)
	}
	for i, c := range a.requesters {
		if c.From != "chat:"+hook || c.May != control.OpDashboardRequest || c.DashboardGrant != nil {
			t.Fatal("request did not retain the member's authority")
		}
		if a.requests[i].Reference != "member-ref" || a.requests[i].Scope != "" {
			t.Fatal("request changed the explicit reference routing")
		}
	}
	for i, c := range a.minters {
		if c.From != "chat:"+hook || c.May != control.OpSignIn || !reflect.DeepEqual(c.DashboardGrant, a.status.Grant) || c.DashboardGrant == nil || a.ways[i] != control.WayWeb {
			t.Fatal("link minting lost the exact member grant or selected route")
		}
	}
}

func TestDashboardMemberResumeLeavesNoDurableBytes(t *testing.T) {
	for _, lang := range []struct{ name, instance, person, want string }{
		{"default-English", "", "", "en"},
		{"instance-Japanese", "ja", "", "ja"},
		{"person-Japanese", "en", "ja", "ja"},
		{"person-English-override", "ja", "en", "en"},
	} {
		for _, mode := range []string{"success", "refused", "unknown", "backend-error"} {
			t.Run(lang.name+"/"+mode, func(t *testing.T) {
				a, d, markers := memberStorageFixture(t)
				d.mode, a.linkError = mode, mode == "backend-error"
				root, lb := t.TempDir(), &logBuf{}
				f, closeFront := openMemberStorageFront(t, root, d, lb, a, lang.instance, lang.person)
				var step uint64
				observeMemberStorage(t, "before resume", root, f, d, markers, &step)
				c := f.command(chanConv, fake.Person(hook), "member-resume", dashboardCommand,
					surface.Arg{Name: "action", Value: "request-resume"}, surface.Arg{Name: "reference", Value: "member-ref"})
				observeMemberStorage(t, "after private delivery", root, f, d, markers, &step)
				checkMemberStorageCalls(t, a, 1, 1)
				if len(d.attempts) != 1 {
					t.Fatal("expected exactly one private attempt")
				}
				want := wantDashboardLinkText(lang.want, "web", a.link, "")
				if a.linkError {
					want = linkWrapperText[linkApprovalUnavailable].en
					if lang.want == "ja" {
						want = linkWrapperText[linkApprovalUnavailable].ja
					}
				}
				if d.attempts[0].Text != want {
					t.Fatal("private response did not match the member's expected localized text")
				}
				wantPosts, wantReceipt := 1, 1
				if mode == "refused" {
					wantPosts = 0
				}
				if mode == "refused" || mode == "unknown" {
					wantReceipt = 0
				}
				if len(postsIn(d.Driver, d.direct)) != wantPosts {
					t.Fatal("private delivery did not have the simulated outcome")
				}
				var receipts int
				if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_notices WHERE message = 'dashboard-delivered:member-resume'`).Scan(&receipts); err != nil || receipts != wantReceipt {
					t.Fatalf("private completion receipts=%d, want %d (query failed=%t)", receipts, wantReceipt, err != nil)
				}
				f.fe.Command(c)
				observeMemberStorage(t, "same-command replay", root, f, d, markers, &step)
				checkMemberStorageCalls(t, a, 1, 1)
				closeFront()
				observeNoDurableMarkers(t, "after close", root, nil, lb, markers)
				f, _ = openMemberStorageFront(t, root, d, lb, a, lang.instance, lang.person)
				observeMemberStorage(t, "after reopen", root, f, d, markers, &step)
				f.fe.Command(c)
				observeMemberStorage(t, "reopened command replay", root, f, d, markers, &step)
				checkMemberStorageCalls(t, a, 1, 1)
				if len(d.attempts) != 1 || len(postsIn(d.Driver, d.direct)) != wantPosts {
					t.Fatal("recovery retried private delivery without a new explicit command")
				}
				// A fresh status request recovers state without minting. Only a
				// fresh explicit resume may mint again; its replay remains bounded.
				f.command(chanConv, fake.Person(hook), "member-status", dashboardCommand,
					surface.Arg{Name: "action", Value: "request-status"}, surface.Arg{Name: "reference", Value: "member-ref"})
				checkMemberStorageCalls(t, a, 2, 1)
				c = f.command(chanConv, fake.Person(hook), "member-resume-again", dashboardCommand, c.Args...)
				f.fe.Command(c)
				observeMemberStorage(t, "explicit recovery", root, f, d, markers, &step)
				checkMemberStorageCalls(t, a, 3, 2)
				if len(d.attempts) != 3 {
					t.Fatal("explicit recovery exceeded one private attempt per fresh command")
				}
			})
		}
	}
}

func TestDashboardMemberResumeRequiresReadyGrant(t *testing.T) {
	for _, state := range []string{"pending", "revoked", "not-ready", "not-granted", "missing-grant"} {
		t.Run(state, func(t *testing.T) {
			a, d, markers := memberStorageFixture(t)
			switch state {
			case "pending", "revoked":
				a.status.State, a.status.Granted = state, false
			case "not-ready":
				a.status.Ready = false
			case "not-granted":
				a.status.Granted = false
			case "missing-grant":
				a.status.Grant = nil
			}
			root, lb := t.TempDir(), &logBuf{}
			f, closeFront := openMemberStorageFront(t, root, d, lb, a, "en", "ja")
			c := f.command(chanConv, fake.Person(hook), "unavailable-resume", dashboardCommand,
				surface.Arg{Name: "action", Value: "request-resume"}, surface.Arg{Name: "reference", Value: "member-ref"})
			var step uint64
			observeMemberStorage(t, "unavailable member", root, f, d, markers, &step)
			checkMemberStorageCalls(t, a, 1, 0)
			posts := postsIn(d.Driver, d.direct)
			if len(d.attempts) != 1 || len(posts) != 1 || hasMarker(posts[0], markers) || !strings.Contains(posts[0], "ダッシュボード利用申請 member-ref") {
				t.Fatal("an unavailable member received a link or lost the private localized status")
			}
			closeFront()
			observeNoDurableMarkers(t, "unavailable after close", root, nil, lb, markers)
			f, _ = openMemberStorageFront(t, root, d, lb, a, "en", "ja")
			f.fe.Command(c)
			observeMemberStorage(t, "unavailable after reopen", root, f, d, markers, &step)
			checkMemberStorageCalls(t, a, 1, 0)
			if len(d.attempts) != 1 {
				t.Fatal("reopened unavailable request retried private delivery")
			}
		})
	}
}

func TestDashboardMemberStorageScannerPositiveControl(t *testing.T) {
	// This separate disposable database is never the clean fixture store.
	root := t.TempDir()
	st := openDisposableStore(t, root)
	defer st.Close()
	markers := map[string]string{"control": syntheticMarker(t, "MEMBERCONTROL")}
	if _, err := st.DB.Exec(`CREATE TABLE member_link_probe (value TEXT)`); err != nil {
		t.Fatal(redact(err, root))
	}
	if _, err := st.DB.Exec(`INSERT INTO member_link_probe VALUES (?)`, markers["control"]); err != nil {
		t.Fatal(redact(err, root))
	}
	syncWrites(t, st, root)
	if found, _ := markerFiles(t, root, markers); len(found) == 0 {
		t.Fatal("the byte scanner missed the persisted positive control")
	}
	if found := markerRows(t, st.DB, root, markers); len(found) != 1 {
		t.Fatal("the row scanner missed the persisted positive control")
	}
}
