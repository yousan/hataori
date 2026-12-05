package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/surface"
)

const memberFlowLink = "http://127.0.0.1:7466/signin#t=fixture-personal-member"

type memberFlowListener struct {
	*setupListener
	service *dashboardsetup.Service
	grants  []control.DashboardGrant
}

func (l *memberFlowListener) NewMemberLink(ctx context.Context, g control.DashboardGrant, way control.Way) (string, error) {
	if l.service.VerifyGrant(ctx, g, way) != nil {
		return "", control.ErrForbidden
	}
	if way != control.WayLocal || !l.LocalReady(dashboardsetup.DefaultListen) {
		return "", errors.New("fixture listener not serving")
	}
	l.grants = append(l.grants, g)
	return memberFlowLink, nil
}
func attachMemberFlow(r *setupDaemon, l *memberFlowListener) {
	l.service = r.c.Setup.(*dashboardsetup.Service)
	r.c.SignIn = l
	l.service.GrantReady = func(way control.Way) bool {
		return way == control.WayLocal && l.LocalReady(dashboardsetup.DefaultListen)
	}
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
}
func TestMemberDecisionFakeDaemonPrivateApproveResumeRestartAndRevoke(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	r.write(t, []byte(strings.Replace(setupSource, `"trigger":"!go"`, `"dashboard":{"listen":"127.0.0.1:7466"},"trigger":"!go"`, 1)))
	r.restart(t)
	l := &memberFlowListener{setupListener: r.listener}
	attachMemberFlow(r, l)
	r.command("request", "guest-fixture", "request", control.DashboardSetupStatus{})
	p := memberStatus(t, r, "")
	r.command("spoofed-approve", "guest-fixture", "approve", p)
	if got := memberStatus(t, r, ""); got.Granted {
		t.Fatal("requester approved itself")
	}
	r.command("owner-approve", "owner-fixture", "approve", p)
	p = memberStatus(t, r, "")
	if !p.Granted || p.Ready || len(l.grants) != 0 {
		t.Fatal("approval became readiness or automatically issued link")
	}
	r.command("waiting-resume", "guest-fixture", "request-resume", p)
	if len(l.grants) != 0 {
		t.Fatal("unready approved listener minted")
	}
	l.mode, l.listen = "running", dashboardsetup.DefaultListen
	before := r.driver.finished
	c := r.command("ready-resume", "guest-fixture", "request-resume", p)
	if len(l.grants) != 1 || l.grants[0].Requester != "grace" || l.grants[0].Identity != "chat:guest-fixture" || l.grants[0].Scope != "scope-fixture" || r.driver.finished != before+1 {
		t.Fatal("private personal link/completion lost exact approved identity")
	}
	mine := directPosts(r.driver.Driver, "guest-fixture")
	if !strings.Contains(mine[len(mine)-1].Message.Text, "fixture-personal-member") || strings.Contains(mine[len(mine)-1].Message.Text, "fixture-short-lived-single-use") {
		t.Fatal("member received no personal link or an owner link")
	}
	r.restart(t)
	attachMemberFlow(r, l)
	r.f.Command(c)
	if len(l.grants) != 1 {
		t.Fatal("restart cleanup retry minted another link")
	}
	r.driver.refuse = true
	failed := r.command("dm-failed", "guest-fixture", "request-resume", p)
	r.waitAnswer(t, "dm-failed", "could not be delivered privately")
	if len(l.grants) != 2 {
		t.Fatal("failed DM did not attempt one current personal link")
	}
	r.f.Command(failed)
	if len(l.grants) != 2 {
		t.Fatal("DM failure replay minted/resend another link")
	}
	r.driver.refuse = false
	r.command("owner-revoke", "owner-fixture", "revoke", p)
	r.command("revoked-resume", "guest-fixture", "request-resume", p)
	if len(l.grants) != 2 || memberStatus(t, r, "").Granted {
		t.Fatal("revoked cached approval minted")
	}
	if strings.Contains(r.logs.String(), "fixture-personal-member") || strings.Contains(r.logs.String(), "#t=") {
		t.Fatal("personal link reached logs")
	}
}
func TestMemberDecisionAuthorizedCLIAndBrowserBindingShareTheService(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	data := strings.Replace(setupSource, `"scopes":[`, `"scopes":[{"key":"scope-second","client":"chat","people":["grace"],"enabled":true},`, 1)
	r.write(t, []byte(data))
	r.restart(t)
	r.c.Scopes["scope-second"] = core.Scope{Enabled: true, Owner: "chat"}
	r.command("request", "guest-fixture", "request", control.DashboardSetupStatus{})
	p := memberStatus(t, r, "")
	var out, errs strings.Builder
	code := dashboardSetupCLI(context.Background(), []string{"--root", "fixture-root", "approve", p.Reference, p.Version}, &out, &errs, func(string) (control.API, func(), error) {
		return r.c.As(control.Caller{Principal: "ada", May: control.OpDashboardDecision}), func() {}, nil
	})
	if code != 0 {
		t.Fatal("authorized CLI did not share approval operation")
	}
	d := &dashboard.Server{}
	configureDashboardMembers(r.c, d)
	p = memberStatus(t, r, "")
	if !p.Granted || p.Grant == nil {
		t.Fatal("CLI approval was not resumable")
	}
	a, ok := d.MemberFor(context.Background(), *p.Grant, control.WayLocal)
	if !ok {
		t.Fatal("browser did not use approved service")
	}
	scopes, e := a.Scopes(context.Background())
	if e != nil || len(scopes) != 1 || scopes[0].Key != "scope-fixture" {
		t.Fatal("browser binding widened approved scope")
	}
	if _, e := a.DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "revoke", Reference: p.Reference, Version: p.Version}); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("member browser obtained decision capability")
	}
	if d.MayDecide(context.Background(), "grace") || !d.MayDecide(context.Background(), "ada") {
		t.Fatal("settings authority differs from shared current-owner rule")
	}
	if _, e := d.MemberDecision(context.Background(), "ada", control.DashboardSetupRequest{Action: "revoke", Reference: p.Reference, Version: p.Version}); e != nil {
		t.Fatal(e)
	}
	if _, ok := d.MemberFor(context.Background(), *p.Grant, control.WayLocal); ok {
		t.Fatal("cached browser grant survived settings revocation")
	}
}

func TestMemberDecisionFailedApprovalDMKeepsDurableGrantAndTruthfulRecovery(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	r.command("request", "guest-fixture", "request", control.DashboardSetupStatus{})
	p := memberStatus(t, r, "")
	r.driver.refuse = true
	r.command("failed-approval-result", "owner-fixture", "approve", p)
	r.waitAnswer(t, "failed-approval-result", "could not be delivered privately")
	if !memberStatus(t, r, "").Granted {
		t.Fatal("failed result DM lost the already committed approval")
	}
	for _, call := range r.driver.Calls(surface.Conversation{Channel: "scope-fixture"}) {
		if call.Message.ReplyTo == nil || call.Message.ReplyTo.ID != "failed-approval-result" {
			continue
		}
		text := call.Message.Text
		if !strings.Contains(text, "request-review") || strings.Contains(text, "No access was granted") || strings.Contains(text, "request-status") || strings.Contains(text, p.Reference) || strings.Contains(text, p.Version) || strings.Contains(text, "grace") {
			t.Fatal("failed owner DM reported a false decision or exposed private recovery metadata")
		}
	}
	r.restart(t)
	if !memberStatus(t, r, "").Granted {
		t.Fatal("restart lost an approval whose result DM failed")
	}
	if strings.Contains(r.logs.String(), p.Reference) || strings.Contains(r.logs.String(), p.Version) {
		t.Fatal("failed DM leaked private decision metadata into logs")
	}
}

type memberStreamFixture struct {
	control.API
	events chan control.Event
	chunks chan control.TerminalChunk
}

func (s memberStreamFixture) Events(context.Context, control.Filter, uint64) (<-chan control.Event, error) {
	return s.events, nil
}
func (s memberStreamFixture) Terminal(context.Context, control.ThreadID, string, uint64) (<-chan control.TerminalChunk, error) {
	return s.chunks, nil
}
func TestCurrentMemberStreamsStopBeforeForwardingAfterRevocation(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"events", "terminal"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var revoked atomic.Bool
			f := memberStreamFixture{events: make(chan control.Event), chunks: make(chan control.TerminalChunk)}
			a := &currentMemberAPI{API: f, check: func(context.Context) error {
				if revoked.Load() {
					return control.ErrForbidden
				}
				return nil
			}}
			if kind == "events" {
				out, e := a.Events(ctx, control.Filter{}, 0)
				if e != nil {
					t.Fatal(e)
				}
				f.events <- control.Event{Pos: 1}
				<-out
				revoked.Store(true)
				f.events <- control.Event{Pos: 2}
				select {
				case _, ok := <-out:
					if ok {
						t.Fatal("revoked stream forwarded private event")
					}
				case <-time.After(time.Second):
					t.Fatal("revoked stream did not stop")
				}
			} else {
				out, e := a.Terminal(ctx, 1, "", 0)
				if e != nil {
					t.Fatal(e)
				}
				f.chunks <- control.TerminalChunk{Pos: 1}
				<-out
				revoked.Store(true)
				f.chunks <- control.TerminalChunk{Pos: 2}
				select {
				case _, ok := <-out:
					if ok {
						t.Fatal("revoked stream forwarded terminal chunk")
					}
				case <-time.After(time.Second):
					t.Fatal("revoked terminal did not stop")
				}
			}
		})
	}
}
