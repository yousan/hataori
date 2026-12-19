package desktopstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A disposable independent caller store, deliberately outside the journal.
// Every reservation and exact acknowledgment is synced before returning. This
// test store is not the parent's missing production checkpoint integration.
type presentationCheckpoint struct {
	Confirmed UpdateAttemptReceipt
	Pending   bool
	Reserved  UpdateAttemptReceipt
}

func readPresentationCheckpoint(t *testing.T, path string) presentationCheckpoint {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint presentationCheckpoint
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		t.Fatal(err)
	}
	return checkpoint
}

func writePresentationCheckpoint(t *testing.T, path string, checkpoint presentationCheckpoint) {
	t.Helper()
	data, err := json.Marshal(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path+".next", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
	syncPresentationDirectory(t, filepath.Dir(path))
}

func syncPresentationDirectory(t *testing.T, path string) {
	t.Helper()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
		t.Fatal(err)
	}
}

// Omit evidence text, hashes and all paths from the Node boundary. These are
// projections of receipts actually returned after reopening, never hand-built
// receipts or a production wire format.
type presentationReceipt struct {
	Binding  UpdateAttemptBinding `json:"binding"`
	Revision int                  `json:"revision"`
	Stage    string               `json:"stage"`
}

func sanitizedPresentationReceipt(r UpdateAttemptReceipt) presentationReceipt {
	return presentationReceipt{r.Binding, r.Revision, r.Stage}
}

func TestUpdateAttemptPresentation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			t.Fatal("Node is required for update-attempt presentation CI checks")
		}
		t.Skip("Node is required for update-attempt presentation checks")
	}
	type row struct {
		Name      string         `json:"name"`
		Journal   map[string]any `json:"journal"`
		Authority map[string]any `json:"authority"`
		Expected  map[string]any `json:"expected"`
	}
	type scenario struct {
		name, stage, fault, recovery, status string
		optimisticAuthority                  bool
		mutate                               func(map[string]any)
	}
	reconcile := "reconciliation_required"
	scenarios := []scenario{
		{name: "prepared", stage: UpdatePrepared, recovery: "pending", status: "unknown"},
		{name: "switch started", stage: UpdateSwitchStarted, recovery: "pending", status: "awaiting_running"},
		{name: "acknowledged reconciled", recovery: "complete", status: "complete"},
		{name: "failed receipt", stage: UpdateFailed, recovery: reconcile, status: "unknown"},
		{name: "unknown journal evidence cannot complete", fault: "pending", recovery: reconcile, status: "unknown"},
		{name: "unacknowledged tail with stale checkpoint", fault: "tail", recovery: reconcile, status: "unknown"},
		{name: "uncertain inspect with valid prefix", fault: "seal", recovery: reconcile, status: "unknown"},
		{name: "failed inspect", fault: "binding", recovery: reconcile, status: "unknown"},
		{name: "mismatched checkpoint revision", fault: "revision", recovery: reconcile, status: "unknown"},
		{name: "foreign attempt observation", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { a["attemptIdentity"] = "other-attempt" }},
		{name: "foreign candidate observation", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { a["candidateIdentity"] = "other-candidate" }},
		{name: "stale observation revision", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { a["observationRevision"] = "old-observation" }},
		{name: "foreign selection revision", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { a["committedSelectionRevision"] = "other-selection" }},
		{name: "receipt alone lacks selection", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { delete(a, "selection") }},
		{name: "receipt alone lacks intent", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { delete(a, "intent") }},
		{name: "receipt alone lacks running proof", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { delete(a, "runningIdentity") }},
		{name: "another running candidate with equal version", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) { a["runningIdentity"] = "other-candidate" }},
		{name: "persistent Stop", recovery: "complete", status: "stopped", mutate: func(a map[string]any) {
			a["recordedIntent"], a["intent"], a["stopConfirmed"] = "stopped", "stopped", true
			delete(a, "runningIdentity")
		}},
		{name: "Stop during running attempt", recovery: reconcile, status: "unknown", mutate: func(a map[string]any) {
			a["intent"], a["stopConfirmed"] = "stopped", true
			delete(a, "runningIdentity")
		}},
		// Adversarial injected facts: optimistic independent observations must
		// not promote an early receipt to acknowledged reconciliation.
		{name: "prepared receipt with optimistic authority", stage: UpdatePrepared, optimisticAuthority: true, recovery: reconcile, status: "unknown"},
		{name: "switch-started receipt with optimistic authority", stage: UpdateSwitchStarted, optimisticAuthority: true, recovery: "pending", status: "awaiting_running"},
		{name: "uncertain inspect despite matching sanitized receipts", fault: "evidence", recovery: reconcile, status: "unknown"},
	}
	var rows []row
	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			root := rootFixture(t)
			journalDir := filepath.Join(root, "journal")
			if err := os.Mkdir(journalDir, 0700); err != nil {
				t.Fatal(err)
			}
			syncPresentationDirectory(t, root)
			checkpointPath := filepath.Join(root, "checkpoint.json")
			writePresentationCheckpoint(t, checkpointPath, presentationCheckpoint{})
			reserve := func(previous, next UpdateAttemptReceipt) error {
				cp := readPresentationCheckpoint(t, checkpointPath)
				if cp.Pending || cp.Confirmed != previous {
					return errors.New("checkpoint reservation conflict")
				}
				cp.Pending, cp.Reserved = true, next
				writePresentationCheckpoint(t, checkpointPath, cp)
				return nil
			}
			acknowledge := func(receipt UpdateAttemptReceipt) {
				cp := readPresentationCheckpoint(t, checkpointPath)
				if !cp.Pending || cp.Reserved != receipt {
					t.Fatal("acknowledgment does not match exact durable reservation")
				}
				writePresentationCheckpoint(t, checkpointPath, presentationCheckpoint{Confirmed: receipt})
			}
			binding := attemptBinding()
			a, err := CreateUpdateAttempt(journalDir, binding, "test-owned prepared evidence", reserve)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if a != nil {
					a.Close()
				}
			})
			acknowledge(a.Latest())
			var stale UpdateAttemptCheckpoint
			stages := []string{}
			if s.stage != UpdatePrepared {
				stages = append(stages, UpdateSwitchStarted)
				if s.stage != UpdateSwitchStarted {
					final := UpdateReconciled
					if s.stage == UpdateFailed {
						final = UpdateFailed
					}
					stages = append(stages, final)
				}
			}
			for i, stage := range stages {
				cp := readPresentationCheckpoint(t, checkpointPath)
				stale = UpdateAttemptCheckpoint{Confirmed: cp.Confirmed}
				if err := a.Close(); err != nil {
					t.Fatal(err)
				}
				a, err = OpenUpdateAttempt(journalDir, binding, stale, reserve)
				if err != nil || a.Latest() != cp.Confirmed {
					t.Fatalf("reopen before advance: %v", err)
				}
				next, err := a.Advance(cp.Confirmed, stage, "test-owned transition evidence")
				if err != nil {
					t.Fatal(err)
				}
				if (s.fault != "pending" && s.fault != "tail") || i != len(stages)-1 {
					acknowledge(next)
				}
			}
			latest := a.Latest()
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			cp := readPresentationCheckpoint(t, checkpointPath)
			checkpoint := UpdateAttemptCheckpoint{Confirmed: cp.Confirmed, Pending: cp.Pending}
			// Explicit adversarial observations: a stale independent checkpoint,
			// damaged test-owned seal, or mismatched requested identity/revision.
			switch s.fault {
			case "tail":
				checkpoint = stale
			case "seal":
				if err := os.WriteFile(filepath.Join(journalDir, "receipt-3.seal"), []byte("adversarial damaged seal\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "binding":
				binding.AttemptID = "other-attempt"
			case "revision":
				checkpoint.Confirmed.Revision++
			case "evidence":
				checkpoint.Confirmed.Evidence = "adversarial mismatched checkpoint evidence"
			}
			before := attemptFiles(t, journalDir)
			history, inspectErr := InspectUpdateAttempt(journalDir, binding, checkpoint)
			inspect := "confirmed"
			if s.fault != "" {
				if !errors.Is(inspectErr, ErrUpdateAttemptUncertain) {
					t.Fatalf("fault must leave inspect uncertain: %v", inspectErr)
				}
				inspect = "unknown"
			} else {
				if inspectErr != nil || len(history) == 0 || history[len(history)-1] != latest {
					t.Fatalf("inspect lost acknowledged receipt: %v", inspectErr)
				}
				a, err = OpenUpdateAttempt(journalDir, binding, checkpoint, reserve)
				if err != nil || a.Latest() != latest {
					t.Fatalf("final reopen: %v", err)
				}
				if err := a.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(before, attemptFiles(t, journalDir)) || cp != readPresentationCheckpoint(t, checkpointPath) {
				t.Fatal("read-only recovery changed durable evidence")
			}
			var receipt any
			if len(history) > 0 {
				receipt = sanitizedPresentationReceipt(history[len(history)-1])
			}
			authority := map[string]any{
				"instanceIdentity": attemptBinding().InstanceID, "attemptIdentity": attemptBinding().AttemptID,
				"candidateIdentity": attemptBinding().CandidateManifest,
				"recordedIntent":    "running", "intent": "running", "previousSelectionRevision": "selection-1",
				"committedSelectionRevision": "selection-2", "currentObservationRevision": "observation-7", "observationRevision": "observation-7",
				"candidateVersion": "1.3.0", "currentVersion": "1.3.0", "runningIdentity": attemptBinding().CandidateManifest,
				"stages":    map[string]string{"verification": "confirmed", "compatibility": "confirmed", "switch": "confirmed", "settlement": "confirmed"},
				"selection": map[string]string{"state": "candidate", "revision": "selection-2", "attemptIdentity": attemptBinding().AttemptID, "candidateIdentity": attemptBinding().CandidateManifest},
			}
			if !s.optimisticAuthority && (s.stage == UpdatePrepared || s.stage == UpdateSwitchStarted) {
				authority["stages"].(map[string]string)["settlement"] = "pending"
				delete(authority, "runningIdentity")
				if s.stage == UpdatePrepared {
					authority["stages"].(map[string]string)["switch"] = "pending"
					authority["selection"] = map[string]string{"state": "previous", "revision": "selection-1"}
				}
			}
			if s.mutate != nil {
				s.mutate(authority)
			}
			rows = append(rows, row{s.name, map[string]any{
				"binding": attemptBinding(), "receipt": receipt, "checkpoint": sanitizedPresentationReceipt(checkpoint.Confirmed),
				"pending": checkpoint.Pending, "inspect": inspect,
			}, authority, map[string]any{"recovery": s.recovery, "status": s.status, "running": s.status == "complete"}})
		})
	}
	if len(rows) != len(scenarios) {
		t.Fatal("not all journal scenarios reached the presentation boundary")
	}
	run := func(rows []row, negative bool) ([]byte, error) {
		t.Helper()
		data, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// Direct invocation keeps stdin available to the fixture; importing
		// node:test still runs its assertions and sets a failing exit status.
		cmd := exec.CommandContext(ctx, node, filepath.Join("..", "..", "desktop", "test", "fixtures", "update-attempt-presentation.mjs"))
		cmd.Stdin = bytes.NewReader(data)
		cmd.Env = append(os.Environ(), fmt.Sprintf("HATAORI_PRESENTATION_NEGATIVE_CONTROL=%d", map[bool]int{false: 0, true: 1}[negative]))
		return cmd.CombinedOutput()
	}
	t.Run("Node fixture", func(t *testing.T) {
		out, err := run(rows, false)
		if err != nil {
			t.Fatalf("presentation fixture failed: %v\n%s", err, out)
		}
		t.Logf("reopened journal presentation:\n%s", out)
	})
	t.Run("negative control", func(t *testing.T) {
		out, err := run(rows[4:5], true)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "unknown journal evidence cannot complete: recovery state") {
			t.Fatalf("negative control did not fail the named assertion: %v\n%s", err, out)
		}
	})
}
