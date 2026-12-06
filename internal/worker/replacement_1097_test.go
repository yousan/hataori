package worker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// Exercise a real fake-agent host, not a fabricated receipt: the end request
// retains a verified connection, then that host exits before it is used.
func TestReplacement1097NaturalExitDuringEnd(t *testing.T) {
	for _, evidence := range []string{"confirmed", "absent-marker", "wrong-marker", "absent-spec", "wrong-spec", "absent-status", "unreadable-status", "incomplete-status", "remaining-socket", "effect-checkpoint"} {
		t.Run(evidence, func(t *testing.T) { replacementNaturalExit1097(t, evidence) })
	}
}

func replacementNaturalExit1097(t *testing.T, evidence string) {
	f := newFixture(t, false)
	f.prepare()
	if rec := f.receipt(f.startRequest()); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.waitReady()
	previous := f.target
	run := f.r.state.Runs[targetKey(previous)]
	dir, err := f.r.ownedWorkspace(previous, f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "untracked-work")
	if err := os.WriteFile(marker, []byte("the only copy of this work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkWorkspace := func() {
		t.Helper()
		current, err := os.Stat(dir)
		if err != nil || !os.SameFile(identity, current) {
			t.Errorf("replacement changed workspace identity: %v", err)
		}
		if b, err := os.ReadFile(marker); err != nil || string(b) != "the only copy of this work\n" {
			t.Errorf("replacement lost untracked work: %q, %v", b, err)
		}
	}
	t.Cleanup(checkWorkspace) // before fixture-owned host/data cleanup, even on failure
	selected, effectReached := false, false
	f.r.options.checkpoint = func(point string) error {
		if point == "end_host_effect" {
			effectReached = true
			if evidence == "effect-checkpoint" {
				return errors.New("controlled lost end reply")
			}
		}
		if point != "end_host_intent" {
			return nil
		}
		selected = true
		// The checkpoint follows owned(run) and the durable end intent.
		// Ask the actual fake process to exit on a second verified host
		// connection, without a PID, signal, or replacement pathname dial.
		c, err := f.r.owned(run)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		request := f.input("exit", "natural-exit")
		var input workerproto.Input
		if err := json.Unmarshal(request.Body, &input); err != nil {
			t.Fatal(err)
		}
		if err := c.Input(input.Data); err != nil {
			t.Fatal(err)
		}
		eventually(t, "owned host's natural exit before the end call", func() bool { return f.r.ended(run) })
		status, present, err := f.r.ownedStatus(run)
		if !present || err != nil || !status.Exited || status.Code != 3 {
			t.Fatal("did not establish actual natural-exit ordering", status, present, err)
		}
		if evidence != "confirmed" && evidence != "effect-checkpoint" {
			alterReplacementEvidence1097(t, f, run, evidence)
			if f.r.ended(run) {
				t.Fatal("negative control still has complete end authority")
			}
		}
		return nil
	}
	m := f.request("end_host", "end-before-transfer", &previous, workerproto.Empty{})
	if evidence == "effect-checkpoint" {
		refused(t, f.call(m), "unavailable")
		if !selected || !effectReached || run.State != "running" {
			t.Fatal("failed effect checkpoint was bypassed", selected, effectReached, run.State)
		}
		return
	}
	rec := f.receipt(m)
	f.r.options.checkpoint = nil
	status, present, statusErr := f.r.ownedStatus(run)
	t.Logf("replacement1097 op=%s receipt=%s run=%s owned_status=%+v present=%v error=%v", rec.Operation, rec.State, run.State, status, present, statusErr)
	if !selected {
		t.Fatal("did not select the end intent boundary")
	}
	if evidence != "confirmed" {
		if rec.State != "unknown" || run.State != "running" || effectReached {
			t.Fatal("missing end authority did not fail closed", rec, run.State, effectReached)
		}
		if oldDir, err := f.r.ownedWorkspace(previous, f.workspace); err != nil || oldDir != dir {
			t.Fatal("unknown end changed workspace authority", oldDir, err)
		}
		next := workerproto.Target{Thread: previous.Thread, Session: "replacement-session", Run: "replacement-run"}
		refused(t, f.call(f.request("prepare", "blocked-replacement", &next, workerproto.Prepare{Policy: []string{}})), "wrong_target")
		checkWorkspace()
		return
	}
	if rec.State != "complete" || run.State != "ended" || !effectReached {
		t.Fatalf("confirmed natural exit left replacement end unresolved: receipt=%s run=%s effect_checkpoint=%v", rec.State, run.State, effectReached)
	}
	next := workerproto.Target{Thread: previous.Thread, Session: "replacement-session", Run: "replacement-run"}
	if rec := f.receipt(f.request("prepare", "prepare-replacement", &next, workerproto.Prepare{Policy: []string{}})); rec.State != "complete" {
		t.Fatal(rec)
	}
	if rec := f.receipt(f.request("bind_workspace", "bind-replacement", &next, workerproto.BindWorkspace{Previous: previous, Workspace: f.workspace})); rec.State != "complete" {
		t.Fatal(rec)
	}
	if _, err := f.r.ownedWorkspace(previous, f.workspace); err == nil {
		t.Fatal("old run retained workspace authority")
	}
	if nextDir, err := f.r.ownedWorkspace(next, f.workspace); err != nil || nextDir != dir {
		t.Fatalf("replacement did not inherit original workspace: %q %v", nextDir, err)
	}
	f.target = next
	if rec := f.receipt(f.startRequest()); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.waitReady()
	checkWorkspace()
	if _, err := os.Stat(filepath.Join(f.r.hostDir(next), host.EventsFile)); err != nil {
		t.Fatal("replacement fake agent did not report its start:", err)
	}
}

// Change only evidence belonging to the already exited disposable fake host.
// Restore it before fixture cleanup; never use these test records as authority.
func alterReplacementEvidence1097(t *testing.T, f *fixture, run *runRecord, evidence string) {
	t.Helper()
	name := host.StatusFile
	switch evidence {
	case "absent-marker", "wrong-marker":
		name = "owner.json"
	case "absent-spec", "wrong-spec":
		name = host.SpecFile
	case "remaining-socket":
		socket := strings.TrimPrefix(host.HookEnv(f.r.hostDir(run.Target)), host.HookEnvVar+"=")
		// Long fixture paths use a host-owned temporary socket directory,
		// which the exited host has already removed. Recreate only that
		// disposable address, exclusively, and remove only our own entries.
		if err := os.Mkdir(filepath.Dir(socket), 0700); err == nil {
			t.Cleanup(func() {
				if err := os.Remove(filepath.Dir(socket)); err != nil {
					t.Error(err)
				}
			})
		} else if !os.IsExist(err) {
			t.Fatal(err)
		}
		file, err := os.OpenFile(socket, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
		t.Cleanup(func() {
			if err := os.Remove(socket); err != nil {
				t.Error(err)
			}
		})
		return
	}
	path := filepath.Join(f.r.hostDir(run.Target), name)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0600); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Error(err)
		}
	})
	switch evidence {
	case "absent-marker", "absent-spec", "absent-status":
		err = os.Remove(path)
	case "wrong-marker", "wrong-spec":
		var record map[string]any
		if err := json.Unmarshal(original, &record); err != nil {
			t.Fatal(err)
		}
		record["identity"] = "a-different-host"
		err = os.WriteFile(path, testJSON(t, record), 0600)
	case "unreadable-status":
		// readPrivate rejects public evidence regardless of the test user's UID.
		err = os.Chmod(path, 0644)
	case "incomplete-status":
		err = os.WriteFile(path, testJSON(t, host.Status{}), 0600)
	default:
		t.Fatal("unknown evidence control", evidence)
	}
	if err != nil {
		t.Fatal(err)
	}
}
