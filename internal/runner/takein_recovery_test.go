package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/holder/tmux"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/window"
)

type takeInRecoveryFixture struct {
	r    *Runner
	spec agent.Spec
	rep  window.Report
	note takenIn
	rec  window.Record
}

func newTakeInRecovery(t *testing.T, prefix int) *takeInRecoveryFixture {
	t.Helper()
	x := storedReader(t, nil)
	r := x.r
	r.Root = t.TempDir()
	r.Machine = &session.Machine{Store: r.Store}
	r.Host = host.Command{Path: os.Args[0], Args: []string{"role", "host"}}
	r.Poll = time.Hour // no window liveness polling; the test drives reads
	r.Tmux = &tmux.Holder{Tmux: filepath.Join(t.TempDir(), "never-run-tmux")}
	ad, err := fake.New([]byte(`{"command":["unused"],"terminal":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Adapters = map[string]agent.Adapter{"test": ad}
	f := &takeInRecoveryFixture{r: r}
	f.spec = agent.Spec{Dir: t.TempDir(), StateDir: StateDir(r.Root, 1), ResumeID: "native-session", TakenIn: true}
	if err := os.MkdirAll(f.spec.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	f.rep = window.Report{Holder: window.Tmux, Server: filepath.Join(t.TempDir(), "tmux.sock") + ",42", Pane: "%1", PID: 123}
	w, err := reportWindow(f.rep)
	if err != nil {
		t.Fatal(err)
	}
	f.note = takenIn{Window: w, Server: f.rep.Server, Pane: f.rep.Pane}
	for _, q := range []string{`UPDATE sessions SET state='creating',launch=0 WHERE id=1`, `UPDATE threads SET state='creating',foreign_workspace=1 WHERE id=1`} {
		if _, err := r.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// The exact durable prefixes of TakeIn, in order. All processes and
	// records here belong to the test; no tmux command or provider runs.
	if prefix >= 1 {
		sb, _ := json.Marshal(storedSpec{Agent: "test", Spec: f.spec})
		fb, _ := json.Marshal(firstInput{Principal: "owner", Dir: f.spec.Dir, Wake: true, NoInput: true})
		if _, err := r.Store.DB.Exec(`UPDATE sessions SET spec=?,first_input=?,created_at=? WHERE id=1`, string(sb), string(fb), time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	if prefix >= 2 {
		b, _ := json.Marshal(host.Spec{Relay: true})
		if err := os.WriteFile(filepath.Join(f.spec.StateDir, host.SpecFile), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if prefix >= 3 {
		pid, err := host.Start(r.Host, f.spec.StateDir, host.Spec{Relay: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { host.Stop(f.spec.StateDir, time.Second, time.Second) })
		if prefix >= 4 {
			if _, err := r.Store.DB.Exec(`UPDATE sessions SET host_pid=?,launch=0 WHERE id=1`, pid); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.rec = window.Record{Server: f.rep.Server, Pane: f.rep.Pane, PID: f.rep.PID, Socket: host.SocketPath(f.spec.StateDir), Thread: 1, Session: 1}
	if prefix >= 5 {
		b, _ := json.Marshal(f.note)
		if err := writeAtomic(filepath.Join(f.spec.StateDir, TakenFile), b); err != nil {
			t.Fatal(err)
		}
	}
	if prefix >= 6 {
		if err := window.WriteRecord(r.Root, f.rec); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(r.Close)
	return f
}

func (f *takeInRecoveryFixture) state(t *testing.T) (string, string) {
	t.Helper()
	var state, reason string
	if err := f.r.Store.DB.QueryRow(`SELECT state,io_error FROM sessions WHERE id=1`).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	return state, reason
}

func TestTakeInRecoveryDurablePrefixes(t *testing.T) {
	for prefix, name := range []string{"session", "spec", "relay-spec", "relay", "host-record", "window-note", "routing-record"} {
		t.Run(name, func(t *testing.T) {
			f := newTakeInRecovery(t, prefix)
			if err := f.r.Reconnect(context.Background()); err != nil {
				t.Fatal(err)
			}
			state, reason := f.state(t)
			if prefix < 6 {
				if state == "idle" || state == "running" || state == "waiting" {
					t.Fatalf("incomplete prefix advertises usable state %q", state)
				}
				if !strings.Contains(reason, "incomplete take-in") {
					t.Fatalf("missing durable incomplete diagnosis: %q", reason)
				}
				if _, err := f.r.get(1); err == nil {
					t.Fatal("incomplete take-in has a follower")
				}
			} else if state != "idle" || reason != "" {
				t.Fatalf("complete take-in: state=%q reason=%q", state, reason)
			}
		})
	}
}

func TestTakeInRecoveryPreservesOtherPendingLaunches(t *testing.T) {
	for _, q := range []string{
		`UPDATE threads SET foreign_workspace=0 WHERE id=1`,
		`UPDATE sessions SET launch=1 WHERE id=1`,
		`UPDATE sessions SET launch=2 WHERE id=1`,
	} {
		t.Run(q, func(t *testing.T) {
			f := newTakeInRecovery(t, 0)
			if _, err := f.r.Store.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
			if err := f.r.Reconnect(context.Background()); err != nil {
				t.Fatal(err)
			}
			state, reason := f.state(t)
			if state != "creating" || reason != "" {
				t.Fatalf("ordinary pending launch changed: state=%q reason=%q", state, reason)
			}
		})
	}
}

func TestTakeInRecoveryRefusesOwnershipMismatch(t *testing.T) {
	for _, field := range []string{"session", "thread", "pid", "socket", "note", "malformed-note", "missing-note", "non-relay", "missing-relay"} {
		t.Run(field, func(t *testing.T) {
			f := newTakeInRecovery(t, 6)
			switch field {
			case "session":
				f.rec.Session++
			case "thread":
				f.rec.Thread++
			case "pid":
				f.rec.PID++
			case "socket":
				f.rec.Socket += ".other"
			case "note":
				f.note.Window.Owned = true
				b, _ := json.Marshal(f.note)
				if err := writeAtomic(filepath.Join(f.spec.StateDir, TakenFile), b); err != nil {
					t.Fatal(err)
				}
			case "malformed-note":
				if err := os.WriteFile(filepath.Join(f.spec.StateDir, TakenFile), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-note":
				if err := os.Remove(filepath.Join(f.spec.StateDir, TakenFile)); err != nil {
					t.Fatal(err)
				}
			case "non-relay":
				if err := os.WriteFile(filepath.Join(f.spec.StateDir, host.SpecFile), []byte(`{"relay":false}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-relay":
				if _, err := host.Stop(f.spec.StateDir, time.Second, time.Second); err != nil {
					t.Fatal(err)
				}
			}
			if err := window.WriteRecord(f.r.Root, f.rec); err != nil {
				t.Fatal(err)
			}
			if err := f.r.follow(1, f.r.Adapters["test"], f.spec, reconnect); err == nil {
				t.Fatal("accepted an incomplete or foreign route")
			}
			state, reason := f.state(t)
			if state == "idle" || !strings.Contains(reason, "incomplete take-in") {
				t.Fatalf("state=%q reason=%q", state, reason)
			}
			rec, ok, err := window.ReadRecord(f.r.Root, f.rep.Server, f.rep.Pane)
			if err != nil || !ok || rec != f.rec {
				t.Fatalf("routing changed: %+v %v %v", rec, ok, err)
			}
			if field != "missing-relay" {
				c, err := host.Dial(f.spec.StateDir)
				if err != nil {
					t.Fatalf("recovery stopped the relay: %v", err)
				}
				c.Close()
			}
		})
	}
}

func TestTakeInRecoveryRoutesEventsOnce(t *testing.T) {
	f := newTakeInRecovery(t, 6)
	for pass := 0; pass < 2; pass++ {
		if err := f.r.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		lv, err := f.r.get(1)
		if err != nil {
			t.Fatal(err)
		}
		if pass == 0 {
			rec, ok, err := window.ReadRecord(f.r.Root, f.rep.Server, f.rep.Pane)
			if err != nil || !ok {
				t.Fatalf("route: %v %v", ok, err)
			}
			for _, payload := range []string{`{"t":"turn","by":"terminal","n":1,"prompt":"hello"}`, `{"t":"text","text":"answer","final":true}`, `{"t":"end","status":"completed"}`} {
				if _, err := host.Call(rec.Socket, []byte(payload), false, time.Second); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !f.r.step(lv) {
			t.Fatal("recovered follower ended")
		}
		f.r.Close()
		for kind, want := range map[string]int{"input": 1, "text": 1, "turn_ended": 1} {
			var n int
			if err := f.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind=?`, kind).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != want {
				t.Fatalf("pass %d: %s count=%d want=%d", pass, kind, n, want)
			}
		}
	}
}

func TestTakeInRecoveryDeferredCleanupPreservesForeignRoute(t *testing.T) {
	f := newTakeInRecovery(t, 6)
	f.rec.Session = 2
	if err := window.WriteRecord(f.r.Root, f.rec); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if err := f.r.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		rec, ok, err := window.ReadRecord(f.r.Root, f.rep.Server, f.rep.Pane)
		if err != nil || !ok || rec != f.rec {
			t.Fatalf("pass %d: foreign route changed: %+v %v %v", pass, rec, ok, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.spec.StateDir, TakenFile)); !os.IsNotExist(err) {
		t.Fatalf("failed attachment note not cleaned: %v", err)
	}
	if c, err := host.Dial(f.spec.StateDir); err == nil {
		c.Close()
		t.Fatal("failed attachment relay not cleaned")
	}
}

func TestTakeInRecoveryDeferredCleanupOfDeadRelay(t *testing.T) {
	f := newTakeInRecovery(t, 6)
	if _, err := host.Stop(f.spec.StateDir, time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if err := f.r.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := window.ReadRecord(f.r.Root, f.rep.Server, f.rep.Pane); err != nil || ok {
		t.Fatalf("failed attachment route not cleaned: %v %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(f.spec.StateDir, TakenFile)); !os.IsNotExist(err) {
		t.Fatalf("failed attachment note not cleaned: %v", err)
	}
}

// A take-in that finished starting, whose relay died while the daemon was
// down, is no incomplete take-in: one Reconnect lets its window go (#1874).
func TestTakeInRecoveryEndedRelayOfFinishedTakeIn(t *testing.T) {
	for _, state := range []string{"idle", "running", "waiting"} {
		t.Run(state, func(t *testing.T) {
			f := newTakeInRecovery(t, 6)
			for _, q := range []string{`UPDATE sessions SET state=? WHERE id=1`, `UPDATE threads SET state=? WHERE id=1`} {
				if _, err := f.r.Store.DB.Exec(q, state); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := host.Stop(f.spec.StateDir, time.Second, time.Second); err != nil {
				t.Fatal(err)
			}
			if err := f.r.Reconnect(context.Background()); err != nil {
				t.Fatal(err)
			}
			// The follower's first step sees the relay's end.
			if lv, err := f.r.get(1); err == nil {
				select {
				case <-lv.done:
				case <-time.After(10 * time.Second):
					t.Fatal("the follower of an ended relay did not end")
				}
			}
			if _, ok, err := window.ReadRecord(f.r.Root, f.rep.Server, f.rep.Pane); err != nil || ok {
				t.Fatalf("hook routing record left: %v %v", ok, err)
			}
			if _, err := os.Stat(filepath.Join(f.spec.StateDir, TakenFile)); !os.IsNotExist(err) {
				t.Fatalf("window note left: %v", err)
			}
			got, reason := f.state(t)
			if got != "asleep" || strings.Contains(reason, "incomplete take-in") {
				t.Fatalf("state=%q io_error=%q", got, reason)
			}
			var n int
			if err := f.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='state' AND CAST(data AS TEXT) LIKE '%incomplete take-in%'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("ended as an incomplete take-in: %d state events", n)
			}
		})
	}
}
