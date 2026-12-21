package supervisor

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func TestSupervisorFallbackAccountWindowEvidence(t *testing.T) {
	ctx := context.Background()
	s, _ := layerSessions(t, new(bytes.Buffer))
	svThread(t, s.Core)
	m := &session.Machine{Store: s.Core.Store, LoginDir: func(string, agent.Spec) string { return "supervisor-login" }}
	account := session.Login{Agent: "fake", Dir: "supervisor-login"}
	start := time.Unix(10_000, 0)
	at := func(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }
	week := agent.LimitWindow{Name: "week", Minutes: 10080, Used: 80}
	hour := agent.LimitWindow{Name: "hour", Minutes: 60, Used: 20}
	var seq uint64
	report := func(minute int, windows ...agent.LimitWindow) {
		t.Helper()
		seq++
		err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.Limits, Seq: seq,
			Limits: &agent.LimitReport{At: at(minute), Every: 5 * time.Minute, Windows: windows}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(minute int, login session.Login, want time.Time, full bool) {
		t.Helper()
		err := m.Store.Update(ctx, func(tx *store.Tx) error {
			got, exhausted, err := accountWindowEvidence(ctx, tx, login, at(minute))
			if err == nil && (!got.Equal(want) || exhausted != full) {
				t.Errorf("minute %d, account %+v: got %v full %t, want %v full %t", minute, login, got, exhausted, want, full)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(0, account, time.Time{}, false)
	report(0)
	check(0, account, time.Time{}, false)
	report(1, week, hour)
	check(1, account, at(1), false)
	check(1, session.Login{Agent: "fake", Dir: "other-login"}, time.Time{}, false)
	check(1, session.Login{Agent: "other", Dir: account.Dir}, time.Time{}, false)
	if _, err := m.Store.DB.Exec(`INSERT INTO machines (key) VALUES ('remote');
		INSERT INTO agent_limits (machine, agent, config_dir, at, every, windows, observations, report_at)
		SELECT 'remote', agent, 'remote-only', at, every, windows, observations, report_at FROM agent_limits`); err != nil {
		t.Fatal(err)
	}
	check(1, session.Login{Agent: "fake", Dir: "remote-only"}, time.Time{}, false)
	week.Used, week.Resets = 100, at(5)
	report(3, week) // the account keeps its older hour and newer full week
	check(3, account, at(3), true)
	check(6, account, at(3), true) // the reset time passing proves no reopen
	week.Used, week.Resets = 10, at(12)
	report(7, week)
	check(7, account, time.Time{}, false) // the omitted hour is too old
	report(8, hour)
	check(8, account, at(7), false)
	check(12, account, time.Time{}, false) // the week described a period that ended
	check(13, account, time.Time{}, false)
	week.Resets = at(30)
	report(10, week, hour)
	report(12, hour)
	check(11, account, time.Time{}, false) // only the newest retained observation is in the future
}
