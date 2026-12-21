package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

type pacePeer struct {
	control.API
	starts, sends, reminders int
	err                      error
}

func (p *pacePeer) Start(context.Context, control.StartRequest) (control.ThreadID, error) {
	p.starts++
	return 12, p.err
}

func (p *pacePeer) Send(context.Context, control.ThreadID, string, control.Input, control.Busy) error {
	p.sends++
	return p.err
}

func (p *pacePeer) Remind(context.Context, control.RemindRequest) (control.RemindAnswer, error) {
	p.reminders++
	return control.RemindAnswer{}, p.err
}

func paceFixture(t *testing.T) (*WindowPacer, *bytes.Buffer) {
	t.Helper()
	c := remindStore(t)
	beside(t, c, control.Idle, "", "")
	log := new(bytes.Buffer)
	b := &Budget{Core: c, Scope: "c1", Clock: at(besideNow), Zone: time.UTC,
		Log: slog.New(slog.NewTextHandler(log, nil))}
	return &WindowPacer{Budget: b, Policy: defaultPace(), Account: WindowAccount{"local", "fake", ""}}, log
}

func putPace(t *testing.T, p *WindowPacer, observations ...WindowObservation) {
	t.Helper()
	data, err := json.Marshal(observations)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Budget.Core.Store.DB.Exec(`INSERT INTO agent_limits(machine,agent,config_dir,at,every,windows,observations,report_at)
		VALUES(?,?,?,0,0,'[]',?,0) ON CONFLICT(machine,agent,config_dir) DO UPDATE SET observations=excluded.observations`,
		p.Account.Machine, p.Account.Agent, p.Account.Directory, string(data))
	if err != nil {
		t.Fatal(err)
	}
}

func TestWindowPacerRefusesNewWorkUntilCatchUp(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	putPace(t, p, paceObservation(besideNow, 26))
	peer := &pacePeer{}
	p.Budget.Window = p
	api := p.Budget.API(peer)
	if _, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "new"}); !errors.Is(err, control.ErrForbidden) ||
		!strings.Contains(err.Error(), "provider window pace") || !strings.Contains(err.Error(), windowTime(besideNow.Add(time.Minute))) {
		t.Fatal("start refusal", err)
	}
	if err := api.Send(ctx, worker, "new-send", control.Input{Text: "work"}, control.Refuse); !errors.Is(err, control.ErrForbidden) ||
		!strings.Contains(err.Error(), "then recheck") {
		t.Fatal("send refusal", err)
	}
	if peer.starts != 0 || peer.sends != 0 {
		t.Fatal("held call reached the peer")
	}
	threads := []Ended{{Thread: worker, Asked: true}}
	if got, until, err := p.Admit(ctx, "c1", threads); err != nil || len(got) != 1 || !until.IsZero() {
		t.Fatal("soft hold stopped supervisor", got, until, err)
	}
	if _, err := api.Remind(ctx, control.RemindRequest{}); err != nil || peer.reminders != 1 {
		t.Fatal("pace restricted reminders", err)
	}
	p.Budget.Clock = at(besideNow.Add(time.Minute))
	if _, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "new"}); err != nil {
		t.Fatal(err)
	}
	if err := api.Send(ctx, worker, "new-send", control.Input{Text: "work"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if peer.starts != 1 || peer.sends != 1 {
		t.Fatal("did not recover at advertised time")
	}
}

func TestWindowPacerFailOpenLogsAndKeepsAuthority(t *testing.T) {
	ctx := context.Background()
	p, log := paceFixture(t)
	peer := &pacePeer{err: control.ErrForbidden}
	api := p.API(peer)
	for _, reason := range []string{"missing window observations", "stale window observation", "window evidence unavailable"} {
		log.Reset()
		switch reason {
		case "stale window observation":
			o := paceObservation(besideNow, 100)
			o.At = besideNow.Add(-time.Minute).UnixMilli()
			o.Every = 60000
			putPace(t, p, o)
		case "window evidence unavailable":
			p.Account.Machine = ""
		}
		if _, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "new"}); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("evidence failure bypassed authority", err)
		}
		if !strings.Contains(log.String(), reason) {
			t.Fatal("missing fail-open reason", log.String())
		}
	}
	if peer.starts != 3 {
		t.Fatal("fail-open did not delegate to existing checks", peer.starts)
	}
	if got, _, err := p.Admit(ctx, "foreign", []Ended{{Thread: worker}}); !errors.Is(err, control.ErrForbidden) || len(got) != 0 {
		t.Fatal("cross-scope gate accepted", got, err)
	}
}

func TestWindowPacerHardStopNoticeIdentityAndRecovery(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	o := paceObservation(besideNow, 96)
	o.Every = 300000
	putPace(t, p, o)
	seen := map[string]string{}
	p.Budget.Tell = func(_ context.Context, thread control.ThreadID, key, text string) error {
		if thread != own {
			t.Fatal("notice did not go to supervisor", thread)
		}
		// The production Tell contract deduplicates durably by key. Retain
		// the first text, as the real notice does across restart.
		if _, ok := seen[key]; !ok {
			seen[key] = text
		}
		return nil
	}
	for i := 0; i < 3; i++ {
		p.Budget.Clock = at(besideNow.Add(time.Duration(i) * time.Minute))
		o.At = p.Budget.now().UnixMilli()
		o.Window.Used++
		// A fresh report may move the reset by a second either way.
		r := besideNow.Add(80*time.Minute + time.Duration(i-1)*time.Second)
		o.Window.Resets = &r
		putPace(t, p, o)
		got, until, err := p.Admit(ctx, "c1", []Ended{{Thread: worker, Asked: true}})
		if err != nil || len(got) != 0 || !until.Equal(p.Budget.now().Add(5*time.Minute)) {
			t.Fatal("hard stop or validity wrong", got, until, err)
		}
		// Reconstructing the pacer loses all process memory; the key still
		// identifies the same window, not the refreshed expiry/percentage.
		p = &WindowPacer{Budget: p.Budget, Policy: p.Policy, Account: p.Account}
	}
	if len(seen) != 1 {
		t.Fatal("refresh/restart changed notice identity", seen)
	}
	for _, text := range seen {
		if !strings.Contains(text, windowTime(besideNow.Add(5*time.Minute))) || !strings.Contains(text, "then recheck") {
			t.Fatal("incorrect notice recovery time", text)
		}
	}
	p.Budget.Clock = at(besideNow.Add(7 * time.Minute))
	if got, until, err := p.Admit(ctx, "c1", []Ended{{Thread: worker}}); err != nil || len(got) != 1 || !until.IsZero() {
		t.Fatal("expired hard stop held wake", got, until, err)
	}
}

// A reset that jitters across a grid line keeps the notice key told in this
// process; the next window of the same name gets a new one.
func TestWindowPacerNoticeKeyResetJitter(t *testing.T) {
	p, _ := paceFixture(t)
	const minutes = 100
	grid := 50 * time.Minute
	line := windowResetGrid(besideNow, minutes).Add(grid / 2) // where rounding flips
	held := func(reset time.Time) windowDecision {
		return windowDecision{Holds: []windowHold{{Name: "account", Minutes: minutes, Reset: reset, WakeUntil: reset}}}
	}
	before, after := line.Add(-time.Second), line.Add(time.Second)
	if windowResetGrid(before, minutes).Equal(windowResetGrid(after, minutes)) {
		t.Fatal("the resets do not cross a grid line")
	}
	first := p.noticeKey(held(before), p.Account)
	if got := p.noticeKey(held(after), p.Account); got != first {
		t.Fatal("jitter across a grid line changed the notice key")
	}
	if got := p.noticeKey(held(before.Add(minutes*time.Minute)), p.Account); got == first {
		t.Fatal("the next window kept the notice key")
	}
	other := WindowAccount{Machine: "m", Agent: "a", Directory: "other"}
	if got := (&WindowPacer{Budget: p.Budget, Policy: p.Policy}).noticeKey(held(before), other); got == first {
		t.Fatal("another account shares the notice key")
	}
}

func TestWindowPacerAcceptedSends(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	putPace(t, p, paceObservation(besideNow, 99))
	_, err := p.Budget.Core.Store.DB.Exec(`INSERT INTO inbox(key,data,accepted_at) VALUES(?,?,0)`, "send:c1\x00stored", `{"Thread":5}`)
	if err != nil {
		t.Fatal(err)
	}
	// An accepted key bypasses only pacing, never the underlying authority.
	peer := &pacePeer{err: control.ErrForbidden}
	api := p.API(peer)
	if err := api.Send(ctx, own, "stored", control.Input{}, control.Refuse); !errors.Is(err, control.ErrForbidden) || peer.sends != 1 {
		t.Fatal("receipt bypassed authorized API", err)
	}
	if err := api.Send(ctx, worker, "stored", control.Input{}, control.Refuse); !errors.Is(err, control.ErrForbidden) || peer.sends != 1 {
		t.Fatal("receipt reused for another target", err)
	}
	// Exercise the real core permission boundary too: finding an accepted
	// key is not a capability to read or send into its thread.
	unprivileged := p.API(p.Budget.Core.As(control.Caller{Principal: "unprivileged"}))
	if err := unprivileged.Send(ctx, own, "stored", control.Input{}, control.Refuse); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("accepted key granted core authority", err)
	}
	if _, err := p.Budget.Core.Store.DB.Exec(`INSERT INTO inbox(key,data,accepted_at) VALUES(?,?,0)`, "start:c1\x00accepted", `2`); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "accepted"}); !errors.Is(err, control.ErrForbidden) || peer.starts != 1 {
		t.Fatal("accepted start did not reach underlying authority", err)
	}
	if _, err := api.Start(ctx, control.StartRequest{Scope: "foreign", Key: "accepted"}); !errors.Is(err, control.ErrForbidden) || peer.starts != 1 {
		t.Fatal("accepted start crossed scope", err)
	}
}

func TestWindowPacerOffDoesNotReadEvidence(t *testing.T) {
	peer := &pacePeer{}
	p := &WindowPacer{} // no budget/store: off must touch neither
	if p.API(peer) != peer {
		t.Fatal("off changed API")
	}
	if _, until, err := p.Admit(context.Background(), "s", nil); err != nil || !until.IsZero() {
		t.Fatal(until, err)
	}
}

func TestWindowPacerDeferredReceiptAndBudget(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	c := p.Budget.Core
	exec(t, c,
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'c1','issuer','owner','idle',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','idle',0,0),(2,2,'fake','idle',0,0)`)
	peer := &deferredBudgetPeer{c: c, now: besideNow}
	p.Budget.Limits.Sends = 1
	api := p.API(p.Budget.API(peer))
	request := control.DeferredSendRequest{Action: "queue", Key: "accepted", Target: worker, Text: "keep this instruction"}
	// No evidence: the ordinary budget admits one reservation.
	receipt, err := api.DeferredSend(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	putPace(t, p, paceObservation(besideNow, 99))
	for range 2 {
		// Reconstruct the ordinary limiter too; only durable receipts/counts
		// survive. Neither the hard stop nor the spent send grant loses it.
		b := &Budget{Core: c, Scope: "c1", Clock: at(besideNow), Zone: time.UTC, Log: c.Log, Limits: Limits{Sends: 1}}
		api = p.API(b.API(peer))
		again, err := api.DeferredSend(ctx, request)
		if err != nil || again.Number != receipt.Number {
			t.Fatal("lost accepted deferred receipt", again, err)
		}
		if u, err := b.Used(ctx); err != nil || u.Sends != 1 {
			t.Fatal("recounted accepted grant", u, err)
		}
	}
	other := request
	other.Key = "new"
	if _, err := api.DeferredSend(ctx, other); !errors.Is(err, control.ErrForbidden) || !strings.Contains(err.Error(), "window pace") {
		t.Fatal("new deferred work bypassed pace", err)
	}
	// A shorter pace expiry cannot advertise recovery before an already
	// exhausted hourly send allowance. The refusal composes both bounds.
	short := paceObservation(besideNow, 96)
	short.Every = 60000
	putPace(t, p, short)
	hour, _ := windows(besideNow)
	if _, err := api.DeferredSend(ctx, other); err == nil || !strings.Contains(err.Error(), windowTime(hour.Add(time.Hour))) {
		t.Fatal("refusal shortened the existing send hold", err)
	}
	if _, err := api.DeferredSend(ctx, control.DeferredSendRequest{Action: "cancel", Number: receipt.Number}); err != nil {
		t.Fatal(err)
	}
	putPace(t, p, paceObservation(besideNow, 0))
	if _, err := api.DeferredSend(ctx, other); !errors.Is(err, control.ErrForbidden) || !strings.Contains(err.Error(), "over budget") {
		t.Fatal("pace recovery bypassed existing hourly budget", err)
	}
}

func TestWindowPacerConcurrentDeferredReceipt(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	c := p.Budget.Core
	exec(t, c,
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'c1','issuer','owner','idle',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','idle',0,0),(2,2,'fake','idle',0,0)`)
	p.Budget.Limits.Sends = 1
	p.Budget.Window = p
	peer := &deferredBudgetPeer{c: c, now: besideNow}
	api := p.Budget.API(peer)
	request := control.DeferredSendRequest{Action: "queue", Key: "shared", Target: worker, Text: "once"}
	var wg sync.WaitGroup
	results := make(chan control.DeferredSend, 8)
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := api.DeferredSend(ctx, request)
			results <- r
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var number int64
	for r := range results {
		if number == 0 {
			number = r.Number
		}
		if r.Number == 0 || r.Number != number {
			t.Fatal("concurrent retry changed receipt", r, number)
		}
	}
	if u, err := p.Budget.Used(ctx); err != nil || u.Sends != 1 {
		t.Fatal("concurrent retries consumed extra grants", u, err)
	}
}

// Without a set account, the windows are those of the account the newest
// session of the supervisor's own thread reported from: not a worker's,
// and not an older session's once a newer one has reported nothing.
func TestWindowPacerReadsTheSupervisorsAccount(t *testing.T) {
	ctx := context.Background()
	p, log := paceFixture(t)
	account := p.Account
	putPace(t, p, paceObservation(besideNow, 26))
	p.Account = WindowAccount{}
	api := p.API(&pacePeer{})
	start := func() error {
		_, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "new"})
		return err
	}
	if err := start(); err != nil || !strings.Contains(log.String(), "no limits reported by the supervisor's session") {
		t.Fatal("no supervisor session held work or logged nothing", err, log.String())
	}
	history := func(a WindowAccount) string {
		data, err := json.Marshal(struct {
			Machine, Agent, Directory string
			Windows                   []WindowObservation
		}{a.Machine, a.Agent, a.Directory, nil})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	session := func(id int, thread control.ThreadID, observations string) {
		t.Helper()
		exec(t, p.Budget.Core, fmt.Sprintf(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,limit_observations)
			VALUES(%d,%d,'fake','idle',0,0,'%s')`, id, thread, observations))
	}
	// A worker on the paced account is not the supervisor's account.
	session(1, worker, history(account))
	session(2, own, history(WindowAccount{"local", "fake", "other-login"}))
	if err := start(); err != nil {
		t.Fatal("another account's windows held work", err)
	}
	session(3, own, history(account))
	if err := start(); !errors.Is(err, control.ErrForbidden) || !strings.Contains(err.Error(), "provider window pace") {
		t.Fatal("the supervisor's own account did not pace", err)
	}
	log.Reset()
	session(4, own, "")
	if err := start(); err != nil || !strings.Contains(log.String(), "no limits reported by the supervisor's session") {
		t.Fatal("an older session's account was used", err, log.String())
	}
}
