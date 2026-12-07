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
