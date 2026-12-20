package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// This runner records the same per-session config lookup as launch, without
// starting a host, provider or terminal. All replacements use the real core API.
type fallbackRetryRunner struct {
	core.Runner
	sessions *Sessions
	config   runner.LaunchConfig
	started  core.Launch
	resumed  int64
}

func (r *fallbackRetryRunner) lookup(ctx context.Context, sid int64, name string) error {
	cfg, _ := r.sessions.Config("c1", name)
	var err error
	r.config, err = r.sessions.SessionConfig(ctx, sid, cfg)
	return err
}
func (r *fallbackRetryRunner) Start(ctx context.Context, l core.Launch) error {
	r.started = l
	return r.lookup(ctx, l.Session, l.Agent)
}
func (r *fallbackRetryRunner) Resume(ctx context.Context, sid int64, _ core.FirstInput) error {
	r.resumed = sid
	var name string
	if err := r.sessions.Core.Store.DB.QueryRowContext(ctx, `SELECT agent FROM sessions WHERE id=?`, sid).Scan(&name); err != nil {
		return err
	}
	return r.lookup(ctx, sid, name)
}

func TestSupervisorFallbackStartAgainKeepsRoleAndNextWake(t *testing.T) {
	for _, role := range []fallbackRole{fallbackRoleMain, fallbackRoleFallback} {
		for _, choice := range []control.StartChoice{control.StartTrusted, control.StartWithoutSettings} {
			t.Run(string(role)+"/"+string(choice), func(t *testing.T) {
				ctx := context.Background()
				s, _ := layerSessions(t, new(bytes.Buffer))
				svThread(t, s.Core)
				now := time.Unix(20000, 0)
				s.Core.Machine = &session.Machine{Store: s.Core.Store, Now: func() time.Time { return now }}
				s.Core.Log = s.Log
				s.Core.Agent = "fake"
				s.Core.People = people.New(nil, "owner", nil)
				s.Core.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
				sv := s.Scopes["c1"]
				sv.Model, sv.Effort = "main-choice", "high"
				sv.Fallback = &instance.SupervisorFallback{Agent: "other", Model: "fallback-choice", Effort: "low"}
				s.Scopes["c1"] = sv
				ad, err := fake.New([]byte(`{"command":["fixture-never-executed"],"confines":true}`))
				if err != nil {
					t.Fatal(err)
				}
				s.Adapters = map[string]agent.Adapter{"fake": ad, "other": ad}
				s.Core.SelectFresh = s.SelectFresh
				r := &fallbackRetryRunner{sessions: s}
				s.Core.Runner = r
				current := int64(1)
				name, wantModel, wantEffort := "fake", "main-choice", "high"
				state := fallbackSelectionState{Thread: 1, Directory: "/root/confined/1", Role: role, Generation: 3}
				if role == fallbackRoleFallback {
					current, name, wantModel, wantEffort = 2, "other", "fallback-choice", "low"
					state.MainUsedUpAt = now.Add(-time.Minute)
					sessionOf(t, s.Core, 1, current)
					if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET state='closed',spec='{}' WHERE id=1`); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET state='asleep',agent=?,spec='{}',model=?,effort=? WHERE id=?`, name, wantModel, wantEffort, current); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Core.Store.DB.Exec(`UPDATE threads SET state='asleep' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
				runtime := fallbackRuntime{State: state, Session: current, MainSession: 1, MainWindows: []string{"week"}}
				raw, _ := json.Marshal(runtime)
				if _, err := s.Core.Store.DB.Exec(`INSERT INTO supervisor_fallbacks(scope,thread,state) VALUES('c1',1,?)`, string(raw)); err != nil {
					t.Fatal(err)
				}
				// Establish fallback availability through the normalized local account.
				if _, err := s.Core.Store.DB.Exec(`INSERT INTO agent_limits(machine,agent,config_dir,at,every,report_at,windows,observations) VALUES('local','other','',?,86400000,?,'[{"name":"week","used":20}]','[]')`, now.UnixMilli(), now.UnixMilli()); err != nil {
					t.Fatal(err)
				}
				fresh := s.Core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpSend, NoAnswer: true})
				wake := func(to uint64) {
					t.Helper()
					key := WakeKey(1, to)
					if _, err := s.Core.Store.DB.Exec(`INSERT INTO supervisor_wakes(scope,pos,send_to,send_key) VALUES('c1',0,?,?) ON CONFLICT(scope) DO UPDATE SET send_to=excluded.send_to,send_key=excluded.send_key`, int64(to), key); err != nil {
						t.Fatal(err)
					}
					if err := fresh.Send(ctx, 1, key, control.Input{Text: "retained wake"}, control.Refuse); err != nil {
						t.Fatal(err)
					}
				}
				settle := func(sid int64, seq uint64, key string) {
					t.Helper()
					for _, in := range []session.Input{
						{Kind: session.AgentEvent, Agent: agent.Event{Seq: seq + 1, Kind: agent.SessionReady, SessionID: fmt.Sprint("session-", sid)}},
						{Kind: session.Send, Principal: "owner", Key: key, Text: "retained wake"},
						{Kind: session.AgentEvent, Agent: agent.Event{Seq: seq + 2, Kind: agent.TurnEnded, Status: agent.Completed}},
					} {
						if err := s.Core.Machine.Apply(ctx, sid, in); err != nil {
							t.Fatal(err)
						}
					}
					var state control.State
					if err := s.Core.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=?`, sid).Scan(&state); err != nil {
						t.Fatal(err)
					}
					if state == control.Idle {
						if err := s.Core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET spec='{}',first_input='',launch=0 WHERE id=?`, sid); err != nil {
						t.Fatal(err)
					}
				}
				wake(10) // Persist selection through a real accepted own wake.
				settle(current, 0, WakeKey(1, 10))
				// A later ordinary resume can be blocked by a start dialog.
				// A fresh aside failure instead restores the prior conversation.
				person := s.Core.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpSend})
				if err := person.Send(ctx, 1, "blocked-start", control.Input{Text: "retained wake"}, control.Refuse); err != nil {
					t.Fatal(err)
				}
				if err := s.Core.Machine.Apply(ctx, current, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{"settings.json"}}}); err != nil {
					t.Fatal(err)
				}
				owner := s.Core.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpTrust | control.OpStart})
				if choice == control.StartTrusted {
					err = owner.Trust(ctx, 1, current, []string{"settings.json"})
				} else {
					err = owner.StartWithoutSettings(ctx, 1, current)
				}
				if err != nil {
					t.Fatal(err)
				}
				next := r.started.Session
				if next <= current || r.started.Thread != 1 || r.started.Agent != name || r.started.Key != "blocked-start" || r.started.AcceptedOperation != control.OpSend {
					t.Fatalf("replacement lost accepted input: %+v", r.started)
				}
				if r.config.Model != wantModel || r.config.Effort != wantEffort {
					t.Errorf("replacement lost %s config: %+v", role, r.config)
				}
				var confined, without bool
				if err := s.Core.Store.DB.QueryRow(`SELECT confined,no_project_settings FROM threads WHERE id=1`).Scan(&confined, &without); err != nil {
					t.Fatal(err)
				}
				if !confined || without != (choice == control.StartWithoutSettings) {
					t.Fatalf("replacement changed confinement/settings choice: %t %t", confined, without)
				}
				settle(next, 0, "blocked-start")
				ready, err := s.FallbackReady(ctx, "c1")
				if err != nil || !ready {
					t.Fatalf("replacement permanently holds %s wake: ready=%t, %v", role, ready, err)
				}
				wake(20)
				if r.resumed != next || r.config.Model != wantModel || r.config.Effort != wantEffort {
					t.Fatalf("next wake lost selected session/config: sid=%d cfg=%+v", r.resumed, r.config)
				}
				if err := s.Core.Store.DB.QueryRow(`SELECT state FROM supervisor_fallbacks WHERE scope='c1'`).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(raw), &runtime); err != nil {
					t.Fatal(err)
				}
				if runtime.Session != next || runtime.State.Role != role || runtime.State.Generation != 3 {
					t.Fatalf("replacement changed role/generation: %+v", runtime)
				}
				// Replacing an adapter in config is not succession. Neither
				// the new choices nor a matching event grant that change.
				s.Adapters["replacement-provider"] = ad
				changed := s.Scopes["c1"]
				if role == fallbackRoleFallback {
					changed.Fallback = &instance.SupervisorFallback{Agent: "replacement-provider", Model: "unrelated-choice", Effort: "max"}
				} else {
					changed.Agent = "replacement-provider"
					changed.Model = "unrelated-choice"
					changed.Effort = "max"
				}
				s.Scopes["c1"] = changed
				base, _ := s.Config("c1", name)
				got, err := s.SessionConfig(ctx, next, base)
				if err != nil || len(got.Changed(base)) != 0 {
					t.Fatalf("replacement inherited another configured adapter's choices: %+v, %v", got, err)
				}
				ready, err = s.FallbackReady(ctx, "c1")
				if err != nil || ready {
					t.Fatalf("configuration change adopted an unrelated adapter: %t, %v", ready, err)
				}

			})
		}
	}
}

func TestSupervisorFallbackSuccessorRejectsUnrelatedReplacements(t *testing.T) {
	for _, bad := range []string{"unrecorded", "unknown reason", "different adapter", "different destination thread", "foreign chain", "unconfined", "conversation", "backward edge"} {
		t.Run(bad, func(t *testing.T) {
			s, _ := layerSessions(t, new(bytes.Buffer))
			svThread(t, s.Core)
			sessionOf(t, s.Core, 1, 2)
			if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,kind,confined,started_by,state,created_at,updated_at) VALUES(2,'c1','separate','supervisor',1,'owner','idle',0,0)`); err != nil {
				t.Fatal(err)
			}
			sessionOf(t, s.Core, 2, 3)
			sessionOf(t, s.Core, 2, 4)
			old, next, eventThread := int64(1), int64(2), control.ThreadID(1)
			reason := core.ReasonTrusted
			switch bad {
			case "unknown reason":
				reason = "unrecognized replacement"
			case "different adapter":
				if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET agent='unrelated' WHERE id=2`); err != nil {
					t.Fatal(err)
				}
			case "different destination thread":
				next = 3
			case "foreign chain":
				old, next = 3, 4
			case "unconfined":
				if _, err := s.Core.Store.DB.Exec(`UPDATE threads SET confined=0 WHERE id=1`); err != nil {
					t.Fatal(err)
				}
			case "conversation":
				if _, err := s.Core.Store.DB.Exec(`UPDATE threads SET kind='conversation' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
			case "backward edge":
				old, next = 2, 1
			}
			if bad != "unrecorded" {
				err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
					data, _ := json.Marshal(map[string]any{"session": old, "new_session": next, "reason": reason})
					_, err := tx.Append(context.Background(), control.Event{Thread: eventThread, Kind: "session_replaced", Data: data})
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := fallbackSuccessor(context.Background(), s.Core.Store.DB, 1, old, next)
			if err != nil || got {
				t.Fatalf("%s inherited a selection: %t, %v", bad, got, err)
			}
		})
	}
}
