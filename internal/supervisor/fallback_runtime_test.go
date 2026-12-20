package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
)

func TestSupervisorFallbackSessionConfigIsBoundToSelectedSessionAndAdapter(t *testing.T) {
	s, _ := layerSessions(t, new(bytes.Buffer))
	svThread(t, s.Core)
	sv := s.Scopes["c1"]
	sv.Fallback = &instance.SupervisorFallback{Agent: "fake", Model: "fallback-only", Effort: "low"}
	s.Scopes["c1"] = sv
	r := fallbackRuntime{Session: 1, State: fallbackSelectionState{Role: fallbackRoleFallback}}
	raw, _ := json.Marshal(r)
	if _, err := s.Core.Store.DB.Exec(`INSERT INTO supervisor_fallbacks(scope,thread,state) VALUES('c1',1,?)`, string(raw)); err != nil {
		t.Fatal(err)
	}
	base := runner.LaunchConfig{Model: "ordinary", Effort: "high"}
	got, err := s.SessionConfig(context.Background(), 1, base)
	if err != nil || got.Model != "fallback-only" || got.Effort != "low" {
		t.Fatalf("selected own session: %+v, %v", got, err)
	}
	// Even another session of the same thread and adapter cannot inherit it.
	sessionOf(t, s.Core, 1, 2)
	got, err = s.SessionConfig(context.Background(), 2, base)
	if err != nil || len(got.Changed(base)) != 0 {
		t.Fatalf("fallback leaked to another session: %+v, %v", got, err)
	}
	err = s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		data, _ := json.Marshal(map[string]any{"session": 1, "new_session": 2, "reason": string(agent.CannotResume)})
		_, err := tx.Append(context.Background(), control.Event{Thread: 1, Kind: "session_replaced", Data: data})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.SessionConfig(context.Background(), 2, base)
	if err != nil || got.Model != "fallback-only" {
		t.Fatalf("native replacement lost selected config: %+v, %v", got, err)
	}
	// Changing the configured fallback must not pass its choices to a
	// selected session that still belongs to the previous adapter.
	sv.Fallback = &instance.SupervisorFallback{Agent: "different", Model: "wrong-provider-model"}
	s.Scopes["c1"] = sv
	got, err = s.SessionConfig(context.Background(), 1, base)
	if err != nil || len(got.Changed(base)) != 0 {
		t.Fatalf("fallback leaked across adapters: %+v, %v", got, err)
	}
}

func TestSupervisorFallbackFreshRejectsKeyPrefixesWithoutDurableOwnWake(t *testing.T) {
	s, _ := layerSessions(t, new(bytes.Buffer))
	svThread(t, s.Core)
	sv := s.Scopes["c1"]
	sv.Fallback = &instance.SupervisorFallback{Agent: "other"}
	s.Scopes["c1"] = sv
	err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		choice, err := s.SelectFresh(context.Background(), tx, 1, 1, WakeKey(1, 42))
		if err != nil || choice != nil {
			t.Fatalf("unrecorded wake received selection: %+v, %v", choice, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorFallbackScopeStopRequiresTheFailedLocalLogin(t *testing.T) {
	s, _ := layerSessions(t, new(bytes.Buffer))
	svThread(t, s.Core)
	s.Core.Agent = "fake"
	if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET spec='{}' WHERE id=1;
		INSERT INTO threads(id,scope,key,kind,confined,started_by,state,created_at,updated_at) VALUES(2,'c1','conversation','conversation',1,'person','idle',0,0);
		INSERT INTO sessions(id,thread_id,agent,state,spec,created_at,updated_at) VALUES(2,2,'fake','idle','{}',0,0);
		INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(20,'c1','',2,1000,'turn_ended','{"session":2,"outcome":"failure","reason":"limit"}');
		INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('c1',2,20,2000,1,1)`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, agent, dir string
		want             bool
	}{
		{"main login conversation", "fake", "", true},
		{"another adapter", "other", "", false},
		{"another login", "fake", "different-login", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"spec": map[string]string{"ConfigDir": tc.dir}})
			if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET agent=?,spec=? WHERE id=2`, tc.agent, string(raw)); err != nil {
				t.Fatal(err)
			}
			got, err := s.FallbackStop(context.Background(), "c1")
			if err != nil || got != tc.want {
				t.Fatalf("fallback eligibility=%t, %v; want %t", got, err, tc.want)
			}
		})
	}
}
