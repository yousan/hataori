package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const setupSource = `{"owner":"ada","people":[{"name":"ada","ids":["chat:owner-fixture"]},{"name":"grace","ids":["chat:guest-fixture"]}],"trigger":"!go","idle":"30m","scopes":[{"key":"scope-fixture","client":"chat","people":["grace"],"enabled":true}],"drivers":{"chat":{"credential":"fixture-private-value"}}}`
const setupLink = "http://127.0.0.1:7466/signin#t=fixture-short-lived-single-use"

type setupDriver struct {
	*fake.Driver
	finished int
	refuse   bool
}

func (d *setupDriver) FinishCommand(context.Context, surface.MessageRef) error {
	d.finished++
	return nil
}
func (d *setupDriver) Post(ctx context.Context, c surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if d.refuse && strings.HasPrefix(c.Channel, "direct") {
		return surface.MessageRef{}, fmt.Errorf("refused content: %s", m.Text)
	}
	return d.Driver.Post(ctx, c, key, m)
}

type setupListener struct {
	listen, mode string
	minted       int
	beforeMint   func()
}

func (l *setupListener) LocalReady(listen string) bool {
	return l.mode == "running" && listen == l.listen
}
func (l *setupListener) NewReadyLink(ctx context.Context, person string, way control.Way) (string, error) {
	if l.beforeMint != nil {
		l.beforeMint()
	}
	if !l.LocalReady(dashboardsetup.DefaultListen) {
		return "", errors.New("fixture listener unavailable")
	}
	return l.NewLink(ctx, person, way)
}
func (l *setupListener) NewLink(_ context.Context, person string, way control.Way) (string, error) {
	if way == "" {
		way = control.WayLocal
	}
	// Ordinary minting alone is deliberately insufficient evidence of
	// serving, just as a bound real server's ordinary NewLink can succeed.
	if person != "ada" || way != control.WayLocal {
		return "", errors.New("fixture listener unavailable")
	}
	l.minted++
	return setupLink, nil
}

type setupDaemon struct {
	root     string
	st       *store.Store
	c        *core.Core
	f        *chat.FrontEnd
	driver   *setupDriver
	listener *setupListener
	logs     bytes.Buffer
	stop     func()
}

func newSetupDaemon(t *testing.T) *setupDaemon {
	t.Helper()
	r := &setupDaemon{root: t.TempDir(), driver: &setupDriver{Driver: fake.New()}, listener: &setupListener{}}
	for _, dir := range []string{"config", "state"} {
		if err := os.Mkdir(filepath.Join(r.root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r.write(t, []byte(setupSource))
	r.start(t)
	t.Cleanup(func() { r.stop() })
	return r
}
func (r *setupDaemon) write(t *testing.T, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, instance.ConfigFile), data, 0600); err != nil {
		t.Fatal(err)
	}
}
func (r *setupDaemon) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := store.Open(ctx, r.root)
	if err != nil {
		t.Fatal(err)
	}
	r.st = st
	data, err := os.ReadFile(filepath.Join(r.root, instance.ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := instance.ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(&r.logs, nil))
	r.c = &core.Core{Store: st, People: cfg.People, Log: log, Scopes: map[string]core.Scope{"scope-fixture": {Enabled: true, Owner: "chat"}}}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := configureLocalDashboardSetup(ctx, root, cfg, st, r.c); err != nil {
		t.Fatal(err)
	}
	r.listener.listen = ""
	if cfg.Dashboard != nil && cfg.Dashboard.Local != nil {
		r.listener.listen = cfg.Dashboard.Local.Listen
		r.c.SignIn = r.listener
	}
	out := &chat.Outbox{Store: st, Client: "chat", Driver: r.driver, Log: log}
	r.f = &chat.FrontEnd{Name: "chat", Trigger: "!go", People: cfg.People, Log: log, Driver: r.driver, Outbox: out, API: r.c.As, Scopes: map[string]chat.Scope{"scope-fixture": {Enabled: true}}, SignInHost: "fixture-instance"}
	done := make(chan struct{})
	go func() { out.Run(ctx); close(done) }()
	r.stop = func() { cancel(); <-done; root.Close(); st.Close() }
}
func (r *setupDaemon) restart(t *testing.T) { r.stop(); r.start(t) }
func (r *setupDaemon) command(id, who, action string, p control.DashboardSetupStatus) surface.Command {
	conv := surface.Conversation{Channel: "scope-fixture"}
	ref := surface.MessageRef{Conv: conv, ID: id}
	c := surface.Command{Conv: conv, Author: fake.Person(who), ID: id, Name: "dashboard", Reply: &ref, Args: []surface.Arg{{Name: "action", Value: action}, {Name: "reference", Value: p.Reference}, {Name: "version", Value: p.Version}}}
	r.f.Command(c)
	return c
}
func (r *setupDaemon) latest(t *testing.T) control.DashboardSetupStatus {
	t.Helper()
	s, err := r.c.As(control.Caller{Principal: "ada", May: control.OpSetup}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func (r *setupDaemon) lastDM(t *testing.T) string {
	t.Helper()
	p := directPosts(r.driver.Driver, "owner-fixture")
	if len(p) == 0 {
		t.Fatal("no private result")
	}
	return p[len(p)-1].Message.Text
}
func (r *setupDaemon) waitAnswer(t *testing.T, id, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range r.driver.Calls(surface.Conversation{Channel: "scope-fixture"}) {
			if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == id && strings.Contains(c.Message.Text, want) {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("private command answer absent")
}
func TestSetupFakeDaemonChatSlashRestartAndPrivateCompletion(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	// Text and slash enter the same core operation, without an agent or socket.
	r.f.Message(surface.Inbound{Ref: surface.MessageRef{Conv: surface.Conversation{Channel: "scope-fixture"}, ID: "text-plan"}, Author: fake.Person("owner-fixture"), Text: "!go dashboard plan"})
	p := r.latest(t)
	if p.State != "requested" || p.Ready || p.Applied {
		t.Fatal("plan changed readiness")
	}
	r.command("denied", "guest-fixture", "apply", p)
	r.waitAnswer(t, "denied", "Only the current owner")
	stale := p
	stale.Version = "stale"
	r.command("stale", "owner-fixture", "apply", stale)
	if r.latest(t).Applied {
		t.Fatal("stale apply succeeded")
	}
	r.command("apply", "owner-fixture", "apply", p)
	if s := r.latest(t); !s.RestartRequired || s.Ready {
		t.Fatal("apply claimed a running dashboard")
	}
	r.command("unready", "owner-fixture", "resume", p)
	if r.listener.minted != 0 {
		t.Fatal("unavailable listener minted a link")
	}
	r.restart(t)
	for _, mode := range []string{"busy", "wrong"} {
		r.listener.mode = mode
		r.command(mode, "owner-fixture", "resume", p)
		if r.listener.minted != 0 || r.latest(t).Ready {
			t.Fatal("failed/wrong listener claimed ready")
		}
	}
	r.listener.mode = "running"
	c := r.command("ready", "owner-fixture", "resume", p)
	if r.listener.minted != 1 || !strings.Contains(r.lastDM(t), setupLink) {
		t.Fatal("verified listener failed private delivery")
	}
	before := len(directPosts(r.driver.Driver, "owner-fixture"))
	finished := r.driver.finished
	r.restart(t)
	r.f.Command(c)
	c.Args[0].Value = "cancel"
	r.f.Command(c)
	if r.listener.minted != 1 || len(directPosts(r.driver.Driver, "owner-fixture")) != before || r.driver.finished != finished+2 {
		t.Fatal("duplicate/edited command repeated effects instead of cleanup")
	}
	raw, err := os.ReadFile(filepath.Join(r.root, instance.ConfigFile))
	if err != nil || string(raw) != setupSource {
		t.Fatal("source file overwritten")
	}
	var pending string
	if err := r.st.DB.QueryRow(`SELECT reference||instance||requester||identity||request_key||base_version||version||listen FROM dashboard_setups`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pending, "fixture-private-value") || strings.Contains(pending, "single-use") || strings.Contains(r.logs.String(), "single-use") {
		t.Fatal("pending/log contains secret material")
	}
}
func TestSetupFakeDaemonConfigFallbackDMFailureAndRevocation(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	r.command("plan", "owner-fixture", "plan", control.DashboardSetupStatus{})
	p := r.latest(t)
	plan, err := instance.PlanLocalDashboard([]byte(setupSource), dashboardsetup.DefaultListen)
	if err != nil {
		t.Fatal(err)
	}
	data, err := instance.RenderLocalDashboard([]byte(setupSource), plan)
	if err != nil {
		t.Fatal(err)
	}
	r.write(t, data)
	r.restart(t)
	r.listener.mode = "running"
	r.driver.refuse = true
	r.command("dm-failure", "owner-fixture", "resume", p)
	r.waitAnswer(t, "dm-failure", "direct message could not be sent")
	if s := r.latest(t); s.Reference != p.Reference || !s.Ready {
		t.Fatal("DM failure lost pending config-fallback continuation")
	}
	for _, c := range r.driver.Calls(surface.Conversation{Channel: "scope-fixture"}) {
		if strings.Contains(c.Message.Text, "single-use") || strings.Contains(c.Message.Text, p.Reference) || strings.Contains(c.Message.Text, "fixture-instance") {
			t.Fatal("public failure leaked private result")
		}
	}
	if strings.Contains(r.logs.String(), "single-use") {
		t.Fatal("DM error logged private link")
	}
	r.driver.refuse = false
	r.command("retry", "owner-fixture", "resume", control.DashboardSetupStatus{})
	if !strings.Contains(r.lastDM(t), setupLink) {
		t.Fatal("authenticated latest resume failed")
	}
	r.command("cancel", "owner-fixture", "cancel", p)
	n := r.listener.minted
	r.command("cancelled", "owner-fixture", "resume", p)
	if r.listener.minted != n {
		t.Fatal("cancelled setup delivered link")
	}
	r.write(t, bytes.Replace(data, []byte(`"owner":"ada"`), []byte(`"owner":"grace"`), 1))
	r.command("revoked", "owner-fixture", "resume", p)
	r.waitAnswer(t, "revoked", "Only the current owner")
	if r.listener.minted != n {
		t.Fatal("old owner retained sign-in authority")
	}
}

func TestSetupCLIUsesTheSameAuthenticatedOperation(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	var out, errs bytes.Buffer
	calls := 0
	dial := func(root string) (control.API, func(), error) {
		calls++
		if root != "fixture-root" {
			t.Fatal("wrong CLI root")
		}
		return r.c.As(control.Caller{Principal: "ada", May: control.OpSetup}), func() {}, nil
	}
	run := func(args ...string) int {
		out.Reset()
		errs.Reset()
		return dashboardSetupCLI(context.Background(), append([]string{"--root", "fixture-root"}, args...), &out, &errs, dial)
	}
	if run("help") != 0 || !strings.Contains(out.String(), "instructions_shown") {
		t.Fatal("CLI help failed")
	}
	var n int
	r.st.DB.QueryRow(`SELECT count(*) FROM dashboard_setups`).Scan(&n)
	if n != 0 {
		t.Fatal("CLI help mutated intent")
	}
	if run("plan") != 0 {
		t.Fatal("CLI plan failed")
	}
	p := r.latest(t)
	if run("apply", p.Reference, "stale") == 0 || r.latest(t).Applied {
		t.Fatal("CLI bypassed exact version")
	}
	if run("apply", p.Reference, p.Version) != 0 || !r.latest(t).RestartRequired {
		t.Fatal("CLI apply diverged")
	}
	if run("status") != 0 || run("resume") != 0 || run("cancel", p.Reference, p.Version) != 0 {
		t.Fatal("CLI continuation failed")
	}
	denied := func(string) (control.API, func(), error) {
		return r.c.As(control.Caller{Principal: "grace", May: control.OpSetup}), func() {}, nil
	}
	if dashboardSetupCLI(context.Background(), []string{"--root", "fixture-root", "status", p.Reference}, &out, &errs, denied) == 0 {
		t.Fatal("CLI reference became bearer authority")
	}
	if calls != 7 {
		t.Fatalf("CLI calls=%d", calls)
	}
}

func TestSetupFakeDaemonRechecksAccessAndListenerBeforeMint(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"owner", "listener"} {
		t.Run(change, func(t *testing.T) {
			r := newSetupDaemon(t)
			r.command("plan", "owner-fixture", "plan", control.DashboardSetupStatus{})
			p := r.latest(t)
			r.command("apply", "owner-fixture", "apply", p)
			r.restart(t)
			r.listener.mode = "running"
			if change == "owner" {
				s := r.c.Setup.(*dashboardsetup.Service)
				read := s.Read
				reads := 0
				s.Read = func() ([]byte, error) {
					reads++
					if reads == 5 {
						r.write(t, bytes.Replace([]byte(setupSource), []byte(`"owner":"ada"`), []byte(`"owner":"grace"`), 1))
					}
					return read()
				}
			} else {
				r.listener.beforeMint = func() { r.listener.mode = "busy" }
			}
			r.command("race", "owner-fixture", "resume", p)
			if r.listener.minted != 0 || strings.Contains(r.lastDM(t), "#t=") {
				t.Fatal("changed access/listener delivered a ready URL")
			}
			if change == "owner" {
				r.waitAnswer(t, "race", "You may not sign in")
			}
		})
	}
}

func TestSetupFakeDaemonDefaultLinkNeedsAnObservedLocalListener(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	r.command("plan", "owner-fixture", "plan", control.DashboardSetupStatus{})
	p := r.latest(t)
	r.command("apply", "owner-fixture", "apply", p)
	r.restart(t)
	r.command("default-unserved", "owner-fixture", "", control.DashboardSetupStatus{})
	if r.listener.minted != 0 || strings.Contains(r.lastDM(t), "#t=") {
		t.Fatal("ordinary default dashboard bypassed observed local readiness")
	}
	r.listener.mode = "running"
	r.command("default-ready", "owner-fixture", "", control.DashboardSetupStatus{})
	if r.listener.minted != 1 || !strings.Contains(r.lastDM(t), setupLink) {
		t.Fatal("ordinary ready local dashboard did not deliver")
	}
}
