package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/placement"
	"github.com/yousan/hataori/internal/session"
)

// The barrier is reached only after admission has committed, without running
// git or depending on network speed. Other repositories never wait on it.
type blockedPlacementWorkspace struct {
	Workspaces
	entered chan control.ThreadID
	release chan struct{}
}

func TestRecoveryUsesCurrentAcceptedWakeAfterWaiting(t *testing.T) {
	acceptedWakeAfterWaiting(t, false)
}

func TestWaitingCallerDoesNotReplayOlderAcceptedWake(t *testing.T) {
	acceptedWakeAfterWaiting(t, true)
}

func acceptedWakeAfterWaiting(t *testing.T, direct bool) {
	t.Helper()
	f := newFixture(t, fakeOwner{})
	_, sid := f.asleep(t, "current-wake")
	ctx, cancel := context.WithCancel(context.Background())
	oldInput := FirstInput{AcceptedOperation: control.OpSend, Principal: "owner", Key: "old", Text: "old", Wake: true}
	old, _ := json.Marshal(oldInput)
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET state='creating',launch=1,first_input=? WHERE id=?`, string(old), sid); err != nil {
		t.Fatal(err)
	}
	launchKey := fmt.Sprintf("launch:%d", sid)
	releaseLaunch := sync.OnceFunc(f.core.locks.lock(launchKey))
	var work sync.WaitGroup
	t.Cleanup(func() { releaseLaunch(); cancel(); work.Wait() })
	before := f.runner.Calls()
	done := make(chan error, 1)
	work.Add(1)
	go func() {
		defer work.Done()
		if direct {
			done <- f.core.resume(ctx, sid, oldInput)
		} else {
			done <- f.core.Recover(ctx)
		}
	}()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		f.core.locks.mu.Lock()
		launch := f.core.locks.held[launchKey]
		waiting := launch.users == 2
		f.core.locks.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-deadline:
			t.Fatal("recovery never reached the held operation")
		case <-tick.C:
		}
	}
	// Model acceptance of a newer wake after the earlier effect finished but
	// before it released the launch lock. Recovery must reconstruct this
	// current intent after waiting, rather than replay its old snapshot.
	currentInput := FirstInput{AcceptedOperation: control.OpSend, Principal: "owner", Key: "current", Text: "current", Wake: true}
	current, _ := json.Marshal(currentInput)
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=?`, string(current), sid); err != nil {
		t.Fatal(err)
	}
	releaseLaunch()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovery did not finish")
	}
	want := before + "; resume current"
	if direct {
		want = before
	}
	if got := f.runner.Calls(); got != want {
		t.Fatal("recovery replayed an older accepted intent", got)
	}
	if direct {
		if err := f.core.resume(ctx, sid, currentInput); err != nil || f.runner.Calls() != before+"; resume current" {
			t.Fatal("newer wake was not left for its own handoff", err, f.runner.Calls())
		}
	}
}

type blockedRecoveryWakeRunner struct {
	*placementRunner
	mu       sync.Mutex
	attempts atomic.Int32
	entered  chan struct{}
	release  chan struct{}
}

func (r *blockedRecoveryWakeRunner) Wake(ctx context.Context, sid int64, principal control.Principal) error {
	r.attempts.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attempts.Load() == 1 {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := r.fakeRunner.Wake(ctx, sid, principal); err != nil {
		return err
	}
	_, err := r.store.DB.ExecContext(ctx, `UPDATE sessions SET launch=0 WHERE id=?`, sid)
	return err
}

func TestRecoveryDoesNotRepeatConcurrentAttachmentWake(t *testing.T) {
	f, _, runner, _ := placementFixture(t)
	f.core.Placement = nil
	id, sid := f.asleep(t, "attach-recovery")
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET agent_session_id='conversation' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	r := &blockedRecoveryWakeRunner{placementRunner: runner, entered: make(chan struct{}), release: make(chan struct{})}
	f.core.Runner = r
	before := r.Calls()
	ctx, cancel := context.WithCancel(context.Background())
	var work sync.WaitGroup
	release := sync.OnceFunc(func() { close(r.release) })
	t.Cleanup(func() { release(); cancel(); work.Wait() })
	attached, recovered := make(chan error, 1), make(chan error, 1)
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all | control.OpAttach})
	work.Add(1)
	go func() { defer work.Done(); _, err := owner.AttachTerminal(ctx, id); attached <- err }()
	select {
	case <-r.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("attachment did not reach wake barrier")
	}
	work.Add(1)
	go func() { defer work.Done(); recovered <- f.core.Recover(ctx) }()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		f.core.locks.mu.Lock()
		lock := f.core.locks.held[fmt.Sprintf("launch:%d", sid)]
		waiting := lock != nil && lock.users == 2
		f.core.locks.mu.Unlock()
		// Before the fix, recovery reaches the runner directly. Afterwards
		// it must wait at the core's lock until the first wake commits.
		if waiting || r.attempts.Load() == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("recovery never reached the concurrent wake")
		case <-tick.C:
		}
	}
	release()
	for _, done := range []chan error{attached, recovered} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("wake did not finish")
		}
	}
	if r.Calls() != before+fmt.Sprintf("; wake %d", sid) || r.attempts.Load() != 1 {
		t.Fatal("recovery repeated a completed no-input wake", r.Calls(), r.attempts.Load())
	}
}

func TestRecoveryDoesNotRepeatConcurrentLocalStart(t *testing.T) {
	f, _, runner, _ := placementFixture(t)
	f.core.Placement = nil
	w := &blockedPlacementWorkspace{Workspaces: fakeWorkspaces{}, entered: make(chan control.ThreadID, 1), release: make(chan struct{})}
	f.core.Workspaces = w
	ctx, cancel := context.WithCancel(context.Background())
	var work sync.WaitGroup
	release := sync.OnceFunc(func() { close(w.release) })
	t.Cleanup(func() { release(); cancel(); work.Wait() })
	started, recovered := make(chan error, 1), make(chan error, 1)
	work.Add(1)
	go func() {
		defer work.Done()
		_, err := f.owner.Start(ctx, control.StartRequest{Scope: "s", Thread: "slow", Key: "slow", Repo: "slow", Input: control.Input{Text: "once"}})
		started <- err
	}()
	var id control.ThreadID
	select {
	case id = <-w.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("workspace never reached barrier")
	}
	var sid int64
	if err := f.core.Store.DB.QueryRow(`SELECT id FROM sessions WHERE thread_id=?`, int64(id)).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	work.Add(1)
	go func() { defer work.Done(); recovered <- f.core.Recover(ctx) }()
	// Wait until recovery has read this accepted start and is waiting for
	// its launch lock, so releasing the maker cannot hide the interleaving.
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		f.core.locks.mu.Lock()
		lock := f.core.locks.held[fmt.Sprintf("launch:%d", sid)]
		waiting := lock != nil && lock.users == 2
		f.core.locks.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-deadline:
			t.Fatal("recovery never reached the concurrent launch")
		case <-tick.C:
		}
	}
	release()
	for _, done := range []chan error{started, recovered} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("launch did not finish")
		}
	}
	if runner.Calls() != "start once" || len(w.entered) != 0 {
		t.Fatal("recovery repeated a completed start", runner.Calls(), len(w.entered))
	}
}

func (w *blockedPlacementWorkspace) Make(ctx context.Context, id control.ThreadID, repo string, placed func(Placement) error) (string, error) {
	if repo == "slow" {
		w.entered <- id
		select {
		case <-w.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return w.Workspaces.Make(ctx, id, repo, placed)
}

func TestPlacementSlowWorkspaceDoesNotBlockOtherScope(t *testing.T) {
	for _, dispatch := range []bool{false, true} {
		for _, capacity := range []int{1, 2} {
			name := "start"
			if dispatch {
				name = "dispatch"
			}
			if capacity == 1 {
				name += "/queued"
			} else {
				name += "/room"
			}
			t.Run(name, func(t *testing.T) {
				f, _, _, available := placementFixture(t)
				f.core.Placement.Machines["local"] = PlacementMachine{Limits: placement.Limits{MaxResident: capacity}}
				f.core.Scopes["other"] = f.core.Scopes["s"]
				other := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"other"}, May: all})
				w := &blockedPlacementWorkspace{Workspaces: fakeWorkspaces{}, entered: make(chan control.ThreadID, 1), release: make(chan struct{})}
				f.core.Workspaces = w
				ctx, cancel := context.WithCancel(context.Background())
				var work sync.WaitGroup
				t.Cleanup(func() { close(w.release); cancel(); work.Wait() })
				slow := control.StartRequest{Scope: "s", Key: "same-key", Thread: "slow-link", Repo: "slow"}
				if dispatch {
					*available = false
					if _, err := f.owner.Start(ctx, slow); err != nil {
						t.Fatal(err)
					}
					*available = true
				}
				first := make(chan error, 1)
				work.Add(1)
				go func() {
					defer work.Done()
					if dispatch {
						first <- f.core.DispatchPlacements(ctx)
					} else {
						_, err := f.owner.Start(ctx, slow)
						first <- err
					}
				}()
				var slowID control.ThreadID
				select {
				case slowID = <-w.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("first workspace never reached the barrier")
				}
				reservations, err := f.core.Store.MachineReservations(ctx)
				if err != nil || len(reservations) != 1 || reservations[0].Thread != int64(slowID) {
					t.Fatal("workspace entered without its committed reservation", reservations, err)
				}
				type result struct {
					id  control.ThreadID
					err error
				}
				next := make(chan result, 1)
				request := control.StartRequest{Scope: "other", Key: slow.Key, Thread: "other-link", Repo: "fast"}
				work.Add(1)
				go func() {
					defer work.Done()
					id, err := other.Start(ctx, request)
					next <- result{id, err}
				}()
				var got result
				select {
				case got = <-next:
				case <-time.After(5 * time.Second):
					t.Fatal("different-scope start blocked behind workspace preparation")
				}
				if got.err != nil || got.id == 0 || got.id == slowID {
					t.Fatal(got)
				}
				thread, err := other.Thread(ctx, got.id, 0, 0)
				if err != nil || thread.PlacementPending != (capacity == 1) {
					t.Fatal("wrong durable admission result", thread, err)
				}
				if len(eventsOf(t, f, got.id, "thread_created")) != 1 {
					t.Fatal("start returned without durable acceptance")
				}
				if again, err := other.Start(ctx, request); err != nil || again != got.id || count(t, f.core.Store, "threads") != 2 {
					t.Fatal("deduplication changed", again, err)
				}
				explicit := request
				explicit.Key, explicit.Thread, explicit.Machine = "explicit-full", "explicit-full", "local"
				if id, err := other.Start(ctx, explicit); id != 0 || !errors.Is(err, session.ErrRefused) || count(t, f.core.Store, "threads") != 2 {
					t.Fatal("explicit full-machine start had effects or fell back", id, err)
				}
				reservations, err = f.core.Store.MachineReservations(ctx)
				if err != nil || len(reservations) != capacity {
					t.Fatal("capacity accounting changed", reservations, err)
				}
				select {
				case err := <-first:
					t.Fatal("slow workspace passed its unreleased barrier", err)
				default:
				}
			})
		}
	}
}
