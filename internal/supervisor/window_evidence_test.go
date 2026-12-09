package supervisor

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
)

func TestWindowEvidenceAccountBoundary(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	exec(t, p.Budget.Core, `INSERT INTO machines(key) VALUES('remote')`)
	selected := p.Account
	for i, account := range []WindowAccount{selected, {"remote", "fake", ""}, {"local", "other", ""}, {"local", "fake", "other-login"}} {
		p.Account = account
		putPace(t, p, paceObservation(besideNow.Add(time.Duration(i)*time.Second), 30+i))
	}
	got, err := ReadWindowObservations(ctx, p.Budget.Core.Store.DB, selected)
	if err != nil || len(got) != 1 || got[0].Window.Used != 30 || got[0].At != besideNow.UnixMilli() {
		t.Fatal("selected a different machine/agent/login or newest report", got, err)
	}
	missing := selected
	missing.Directory = "missing"
	if got, err = ReadWindowObservations(ctx, p.Budget.Core.Store.DB, missing); err != nil || len(got) != 0 {
		t.Fatal("missing account fell back", got, err)
	}
	for _, a := range []WindowAccount{{}, {Agent: "fake"}, {Machine: "local"}} {
		if _, err := ReadWindowObservations(ctx, p.Budget.Core.Store.DB, a); err == nil {
			t.Fatal("untrusted tuple accepted")
		}
	}
	if _, err := p.Budget.Core.Store.DB.Exec(`UPDATE agent_limits SET observations='[]',at=?,every=300000,windows='[{"name":"legacy","used":100}]'`, besideNow.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if got, err = ReadWindowObservations(ctx, p.Budget.Core.Store.DB, selected); err != nil || len(got) != 0 {
		t.Fatal("legacy aggregate invented per-window evidence", got, err)
	}
}

// Replay normalized session events, not fabricated provider payloads. The
// existing session reducer owns cached/omitted/reset semantics; this consumer
// must use its kept per-window observation, never its newer report watermark.
func TestWindowEvidenceSessionAgeAndReset(t *testing.T) {
	ctx := context.Background()
	p, _ := paceFixture(t)
	db := p.Budget.Core.Store.DB
	if _, err := db.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,5,'fake','idle',0,0)`); err != nil {
		t.Fatal(err)
	}
	m := &session.Machine{Store: p.Budget.Core.Store}
	var seq uint64
	reset := besideNow.Add(80 * time.Minute)
	push := func(now time.Time, used int, reset time.Time, cached bool, windows bool) {
		t.Helper()
		seq++
		r := &agent.LimitReport{At: now, Every: 5 * time.Minute, Cached: cached}
		if windows {
			r.Windows = []agent.LimitWindow{{Name: "account", Minutes: 100, Used: used, Resets: reset}}
		}
		if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.Limits, Seq: seq, Limits: r}}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []WindowObservation {
		t.Helper()
		got, err := ReadWindowObservations(ctx, db, p.Account)
		if err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
		return got
	}
	push(besideNow, 96, reset, true, true)
	push(besideNow.Add(4*time.Minute), 96, reset, true, true)
	push(besideNow.Add(5*time.Minute), 0, reset, true, false)
	got := read()
	if got[0].At != besideNow.UnixMilli() || got[0].Window.Used != 96 {
		t.Fatal("cached/omitted window renewed", got)
	}
	if d := defaultPace().evaluate(besideNow.Add(5*time.Minute), got); !d.WakeUntil.IsZero() || len(d.Skipped) == 0 {
		t.Fatal("stale cached observation held wake", d)
	}
	// Fresh-read evidence can renew an unchanged value, but the same reset
	// and duration stay attached to that value.
	push(besideNow.Add(6*time.Minute), 96, reset, false, true)
	got = read()
	if got[0].At != besideNow.Add(6*time.Minute).UnixMilli() || !got[0].Window.Resets.Equal(reset) {
		t.Fatal(got)
	}
	if d := defaultPace().evaluate(besideNow.Add(6*time.Minute), got); d.WakeUntil.IsZero() {
		t.Fatal("fresh hard stop lost", d)
	}
	// The later period wins. An older reset arriving afterward cannot
	// roll it back into an exhausted prior window.
	newReset := reset.Add(100 * time.Minute)
	push(reset.Add(time.Minute), 0, newReset, false, true)
	push(reset.Add(2*time.Minute), 99, reset, false, true)
	got = read()
	if got[0].Window.Used != 0 || !got[0].Window.Resets.Equal(newReset) {
		t.Fatal("older period replaced current evidence", got)
	}
	if d := defaultPace().evaluate(reset.Add(2*time.Minute), got); !d.WorkersUntil.IsZero() {
		t.Fatal("new period held", d)
	}
	// The serialized record can be read after all in-memory state is lost.
	var raw string
	if err := db.QueryRow(`SELECT observations FROM agent_limits WHERE machine='local' AND agent='fake' AND config_dir=''`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var roundTrip []WindowObservation
	if err := json.Unmarshal([]byte(raw), &roundTrip); err != nil || len(roundTrip) != 1 || roundTrip[0].At != got[0].At {
		t.Fatal(roundTrip, err)
	}
}
