package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/workerproto"
)

// The fixture speaks the real worker protocol over a disposable local socket;
// its agent is synthetic. The worker itself refuses the answer as stale.
func TestRemoteWorkerStaleRefusalPreservesMachine(t *testing.T) {
	f, _ := remoteFixture(t, false)
	c := enableFixtureAway(t, f)
	seedRemote(t, f, 1, "reply ready")
	waitFor(t, "initial turn", 5*time.Second, f.has("turn_ended", 1))
	lv, err := f.run.get(1)
	if err != nil {
		t.Fatal(err)
	}
	f.run.Close() // stop only this fixture's followers before the direct effect
	if err := f.st.AcknowledgeCatchup(context.Background(), 1, "1"); err != nil {
		t.Fatal(err)
	}
	var failures []error
	m := f.run.Remotes["build"]
	m.Failed = func(err error) { failures = append(failures, err); c.connected.Store(false) }
	f.run.Remotes["build"] = m
	before := remoteAvailabilitySnapshot(t, f)
	token := c.generation.Load()

	a := agent.Actions{Reply: []agent.HookReply{{Call: "no-such-hook", Body: json.RawMessage(`{}`)}}}
	err = f.run.actRemote(lv, a, func(bool) {})
	var refused *machineio.Refused
	if !errors.As(err, &refused) || refused.Code != "stale" || !strings.Contains(err.Error(), "hook is no longer waiting") {
		t.Fatalf("missing the worker's stale refusal: %v", err)
	}
	if len(failures) != 0 || !c.connected.Load() || c.generation.Load() != token {
		t.Errorf("a refusal of one action invalidated the machine: %v", failures)
	}
	if after := remoteAvailabilitySnapshot(t, f); after != before {
		t.Errorf("a refusal of one action changed machine state:\nbefore=%safter=%s", before, after)
	}
	var state string
	remote := lv.io.(*machineio.Remote)
	if err := f.st.DB.QueryRow(`SELECT state FROM session_machine_actions WHERE session_id=1 AND run=? AND operation='answer' ORDER BY id DESC LIMIT 1`, remote.Target.Run).Scan(&state); err != nil || state != "refused" {
		t.Errorf("answer not recorded as refused: %q %v", state, err)
	}
}

// A refusal about the worker itself is still a failure of the machine.
func TestRemoteWorkerUnavailableRefusalStillFailsMachine(t *testing.T) {
	for _, code := range []string{"unavailable", "binding", "incompatible_major", "invalid_message"} {
		err := error(&machineio.Refused{Refusal: &workerproto.Refusal{Code: code, Message: "synthetic"}})
		if actionOnlyFailure(err) {
			t.Errorf("%s refusal treated as one action's failure", code)
		}
	}
	if !actionOnlyFailure(&machineio.Refused{Refusal: &workerproto.Refusal{Code: "stale", Message: "synthetic"}}) {
		t.Error("stale refusal treated as a machine failure")
	}
	if actionOnlyFailure(&workerproto.Refusal{Code: "stale", Message: "not from a receipt"}) {
		t.Error("a refusal outside a receipt treated as one action's failure")
	}
}
