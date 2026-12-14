package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// A crash after the replacement commits but before Start is called leaves
// launch recovery responsible for the one recorded destination session.
type pendingSwitchCrash struct{ *Runner }

func (r pendingSwitchCrash) Start(ctx context.Context, l core.Launch) error {
	if l.Session > 1 {
		panic("pending switch committed before launch")
	}
	return r.Runner.Start(ctx, l)
}

type pendingSwitchRetireRetry struct {
	*Runner
	fail bool
}

func (r *pendingSwitchRetireRetry) Retire(ctx context.Context, id int64) error {
	if r.fail {
		r.fail = false
		return errors.New("temporary retirement failure")
	}
	return r.Runner.Retire(ctx, id)
}

func TestPendingAgentSwitchThroughRunnerRecovery(t *testing.T) {
	for _, restart := range []string{"none", "before application", "after commit", "retire retry"} {
		t.Run(restart, func(t *testing.T) {
			ctx := context.Background()
			rec := &recorder{inputs: map[string][]string{}}
			o := options{conversations: t.TempDir(), wrap: func(a agent.Adapter) agent.Adapter { rec.Adapter = a; return rec }}
			f := newFixture(t, o)
			configure := func(c *core.Core, r *Runner) {
				c.SwitchCaller = func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
					return control.Caller{From: old.From, Scopes: []string{scope}, May: all}, nil
				}
				c.Agents = map[string]core.AgentDefaults{"fake": {}, "other": {}}
				r.Adapters["other"] = r.Adapters["fake"]
			}
			configure(f.core, f.run)
			f.start("tool held 2s\nreply original-completed")
			waitFor(t, "the original turn running", 10*time.Second, f.has("tool_started", 1))
			caller := control.Caller{From: ownerFrom, Scopes: []string{"s"}, May: all}
			req := control.SwitchAgentRequest{ID: thread, Key: "switch-one", Agent: "other"}
			for range 2 {
				if err := f.core.RequestAgentSwitch(ctx, caller, req); err != nil {
					t.Fatal(err)
				}
			}
			for _, key := range []string{"queued-first", "queued-first", "queued-second"} {
				if err := owner(f.core).Send(ctx, thread, key, control.Input{Text: "reply " + key}, control.Interrupt); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.core.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			if len(rec.of(f.root, 1)) != 1 || len(rec.of(f.root, 2)) != 0 {
				t.Fatal("input reached an agent before the original turn ended")
			}

			c, r, st := f.core, f.run, f.st
			rebuild := func() {
				r.Close()
				nextStore, nextCore, nextRunner, err := build(f.root, o, f.log)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { nextRunner.Close(); nextStore.Close() })
				st, c, r = nextStore, nextCore, nextRunner
				configure(c, r)
				if err := r.Reconnect(ctx); err != nil {
					t.Fatal(err)
				}
				if err := c.Recover(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if restart == "before application" {
				rebuild()
			}
			if restart == "after commit" {
				waitFor(t, "original completion", 10*time.Second, func() bool { return counts(t, st)["turn_ended"] == 1 })
				c.Runner = pendingSwitchCrash{r}
				func() {
					defer func() {
						if p := recover(); p != "pending switch committed before launch" {
							t.Fatalf("crash: %v", p)
						}
					}()
					if err := c.ApplyAgentSwitches(ctx); err != nil {
						t.Fatal(err)
					}
					t.Fatal("did not reach the crash seam")
				}()
				var pending int
				st.DB.QueryRow(`SELECT count(*) FROM pending_agent_switches`).Scan(&pending)
				if pending != 0 || counts(t, st)["session_replaced"] != 1 || len(rec.of(f.root, 2)) != 0 {
					t.Fatal("application and pending consumption were not atomic")
				}
				rebuild()
			}
			if restart == "retire retry" {
				waitFor(t, "original completion", 10*time.Second, func() bool { return counts(t, st)["turn_ended"] == 1 })
				c.Runner = &pendingSwitchRetireRetry{Runner: r, fail: true}
				if err := c.ApplyAgentSwitches(ctx); err == nil {
					t.Fatal("temporary launch failure was hidden")
				}
				if counts(t, st)["session_replaced"] != 1 || len(rec.of(f.root, 2)) != 0 {
					t.Fatal("transient retirement repeated or launched the switch")
				}
			}
			runCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); c.RunAgentSwitches(runCtx) }()
			t.Cleanup(func() { cancel(); <-done })
			waitFor(t, "ordered destination turns", 20*time.Second, func() bool { return counts(t, st)["turn_ended"] >= 4 })
			cancel()
			<-done
			if err := c.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			events := counts(t, st)
			if events["session_replaced"] != 1 || events["agent_switch"] != 1 || events["stop"] != 0 {
				t.Fatalf("events: %v\n%s", events, f.log.String())
			}
			var sessions, pending, held int
			st.DB.QueryRow(`SELECT (SELECT count(*) FROM sessions),(SELECT count(*) FROM pending_agent_switches),(SELECT count(*) FROM agent_switch_inputs)`).Scan(&sessions, &pending, &held)
			if sessions != 2 || pending != 0 || held != 0 {
				t.Fatalf("sessions=%d pending=%d held=%d", sessions, pending, held)
			}
			given := rec.of(f.root, 2)
			if len(given) != 3 || !strings.Contains(given[0], "original-completed") || given[1] != "reply queued-first" || given[2] != "reply queued-second" {
				t.Fatalf("destination input: %q", given)
			}
			var outcome string
			st.DB.QueryRow(`SELECT status FROM turns WHERE session_id=1 ORDER BY id LIMIT 1`).Scan(&outcome)
			if outcome != "completion" {
				t.Fatalf("original turn ended %q", outcome)
			}
		})
	}
}
