package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/workerproto"
)

// Gates block only this disposable fixture. Cleanup releases every callback
// before remoteFixture closes its followers. Timers bound failures, not order.
type replacementGate1547 struct {
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func newReplacementGate1547(t *testing.T) *replacementGate1547 {
	g := &replacementGate1547{reached: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(g.open)
	return g
}

func (g *replacementGate1547) stop() {
	g.once.Do(func() { close(g.reached) })
	<-g.release
}

func (g *replacementGate1547) open() {
	select {
	case <-g.release:
	default:
		close(g.release)
	}
}

func (g *replacementGate1547) wait(t *testing.T, stage string) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(8 * time.Second):
		t.Fatalf("missing replacement1547 stage: %s", stage)
	}
}

// Observe the actual fake codec's normalized event, without manufacturing
// agent bytes or changing its actions. Forward its optional fixture interfaces.
type replacementAdapter1547 struct {
	agent.Adapter
	ingested *replacementGate1547
}

func (a replacementAdapter1547) NewCodec(s agent.Spec) agent.Codec {
	return replacementCodec1547{Codec: a.Adapter.NewCodec(s), ingested: a.ingested}
}

type replacementCodec1547 struct {
	agent.Codec
	ingested *replacementGate1547
}

func (c replacementCodec1547) Decode(src agent.Source, line []byte) agent.Actions {
	a := c.Codec.Decode(src, line)
	if cannotResume(a.Events) {
		c.ingested.stop()
	}
	return a
}

func (c replacementCodec1547) RefuseInput(ids []string, reason agent.Reason) agent.Actions {
	return c.Codec.(agent.InputRefuser).RefuseInput(ids, reason)
}

func (c replacementCodec1547) ReconcileHooks(ids []string) agent.Actions {
	return c.Codec.(agent.HookReconciler).ReconcileHooks(ids)
}

func (c replacementCodec1547) DeferredInputReady(command [][]byte) bool {
	return c.Codec.(interface{ DeferredInputReady([][]byte) bool }).DeferredInputReady(command)
}

type replacementSession1547 struct {
	ID, Launch, Offset, Seq int64
	State                   string
}

type replacementRun1547 struct {
	Session               int64
	Run, Workspace, Phase string
	Previous              workerproto.Target
}

type replacementTurn1547 struct {
	ID, Session int64
	Status      string
	Ended       bool
}

type replacementWorkerRun1547 struct {
	Target              workerproto.Target `json:"target"`
	State, Workspace    string
	StatusKnown, Exited bool
	ExitCode            int
}

type replacementReceipt1547 struct {
	Target                workerproto.Target
	Operation, Key, State string
}

type replacementWorkspace1547 struct {
	Target        workerproto.Target `json:"target"`
	Handle        string
	Device, Inode uint64
}

// Only projected synthetic attribution is retained, never prompts, input
// bodies, paths, environment, raw logs, credentials or full request payloads.
type replacementSnapshot1547 struct {
	Stage             string
	Sessions          []replacementSession1547
	Runs              []replacementRun1547
	Turns             []replacementTurn1547
	WorkerRuns        []replacementWorkerRun1547
	Receipts          []replacementReceipt1547
	Workspaces        []replacementWorkspace1547
	Replaced          int
	UnknownEndFailure bool
	ReadError         bool
}

func snapshotReplacement1547(t *testing.T, f *fixture, stage string) replacementSnapshot1547 {
	t.Helper()
	s := replacementSnapshot1547{Stage: stage}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	read := func(q string, scan func(interface{ Scan(...any) error }) error) {
		rows, err := f.st.DB.QueryContext(ctx, q)
		if err != nil {
			s.ReadError = true
			return
		}
		defer rows.Close()
		for rows.Next() {
			if scan(rows) != nil {
				s.ReadError = true
				return
			}
		}
		s.ReadError = s.ReadError || rows.Err() != nil
	}
	read(`SELECT id,launch,log_offset,last_seq,state FROM sessions WHERE thread_id=1 ORDER BY id LIMIT 4`, func(row interface{ Scan(...any) error }) error {
		var v replacementSession1547
		err := row.Scan(&v.ID, &v.Launch, &v.Offset, &v.Seq, &v.State)
		s.Sessions = append(s.Sessions, v)
		return err
	})
	read(`SELECT session_id,run,workspace,phase,previous_run FROM session_machine_runs WHERE session_id IN (1,2) ORDER BY session_id LIMIT 4`, func(row interface{ Scan(...any) error }) error {
		var v replacementRun1547
		var previous string
		err := row.Scan(&v.Session, &v.Run, &v.Workspace, &v.Phase, &previous)
		if err == nil && previous != "" {
			err = json.Unmarshal([]byte(previous), &v.Previous)
		}
		s.Runs = append(s.Runs, v)
		return err
	})
	read(`SELECT id,session_id,status,ended_at IS NOT NULL FROM turns WHERE session_id IN (1,2) ORDER BY id LIMIT 8`, func(row interface{ Scan(...any) error }) error {
		var v replacementTurn1547
		err := row.Scan(&v.ID, &v.Session, &v.Status, &v.Ended)
		s.Turns = append(s.Turns, v)
		return err
	})
	if f.st.DB.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE kind='session_replaced'`).Scan(&s.Replaced) != nil {
		s.ReadError = true
	}
	if f.st.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE kind='state' AND json_extract(data,'$.session')=2 AND json_extract(data,'$.to')='failed' AND json_extract(data,'$.reason')=?)`, "start: "+machineio.ErrUnknown.Error()).Scan(&s.UnknownEndFailure) != nil {
		s.ReadError = true
	}
	root, err := os.OpenRoot(f.run.Remotes["build"].Root)
	if err == nil {
		defer root.Close()
		// Bound reads before decoding; map keys are never used as paths.
		var b []byte
		b, err = replacementFile1097(root, "state/worker/journal.json", 1<<20)
		var j struct {
			Runs     map[string]replacementWorkerRun1547
			Receipts map[string]struct {
				Request struct {
					Target  workerproto.Target
					Op, Key string
				}
				Receipt struct{ State string }
			}
			Workspaces map[string]replacementWorkspace1547
		}
		if err == nil {
			err = json.Unmarshal(b, &j)
		}
		// Refuse overflow rather than silently dropping the critical record.
		if len(j.Runs) > 8 || len(j.Receipts) > 32 || len(j.Workspaces) > 4 {
			s.ReadError = true
		} else if err == nil {
			for key, v := range j.Runs {
				// Journal keys select only fixed status records within the
				// disposable root; neither paths nor status error text is logged.
				if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
					s.ReadError = true
					continue
				}
				data, readErr := replacementFile1097(root, filepath.Join("state/sessions", key, host.StatusFile), 8192)
				var status struct {
					Exited bool
					Code   int
				}
				if readErr == nil && json.Unmarshal(data, &status) == nil {
					v.StatusKnown, v.Exited, v.ExitCode = true, status.Exited, status.Code
				}
				s.WorkerRuns = append(s.WorkerRuns, v)
			}
			for _, v := range j.Receipts {
				s.Receipts = append(s.Receipts, replacementReceipt1547{v.Request.Target, v.Request.Op, v.Request.Key, v.Receipt.State})
			}
			for _, v := range j.Workspaces {
				s.Workspaces = append(s.Workspaces, v)
			}
		}
	}
	s.ReadError = s.ReadError || err != nil
	sort.Slice(s.WorkerRuns, func(i, j int) bool { return s.WorkerRuns[i].Target.Run < s.WorkerRuns[j].Target.Run })
	sort.Slice(s.Receipts, func(i, j int) bool { return s.Receipts[i].Key < s.Receipts[j].Key })
	sort.Slice(s.Workspaces, func(i, j int) bool { return s.Workspaces[i].Handle < s.Workspaces[j].Handle })
	b, _ := json.Marshal(s)
	t.Logf("replacement1547 %s", b)
	return s
}

// The first unproved transition is reported from explicit checkpoint evidence,
// never inferred from elapsed time or from an agent exit alone.
func replacementGap1547(stages []string, endReceipt string) string {
	for i, stage := range []string{"ingested", "committed", "old-end", "bound", "completed"} {
		if i >= len(stages) || stages[i] != stage || (stage == "old-end" && endReceipt != "complete") {
			return stage
		}
	}
	return ""
}

func TestReplacement1547CannotResumeStages(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprintf("unknown-end=%v", unknown), func(t *testing.T) {
			f, _ := remoteFixture(t, false)
			ingested, committed := newReplacementGate1547(t), newReplacementGate1547(t)
			ended, bound := newReplacementGate1547(t), newReplacementGate1547(t)
			f.run.Adapters["fake"] = replacementAdapter1547{f.run.Adapters["fake"], ingested}
			var armed atomic.Bool
			defer armed.Store(false)
			var endCount atomic.Int64
			f.run.point = func(point string) {
				if point == "after cannot resume" {
					committed.stop()
				}
			}
			submitted := false
			t.Cleanup(func() {
				// Preserve the stopped stage before releasing any callback.
				snapshotReplacement1547(t, f, "before-cleanup")
				ingested.open()
				committed.open()
				ended.open()
				bound.open()
				if submitted {
					// launchReplacement runs outside the follower's join. Drain
					// its disposable launch before fixture Close, also on Fatal.
					waitFor(t, "fixture replacement launch settled before cleanup", 10*time.Second, func() bool {
						var state string
						return f.st.DB.QueryRow(`SELECT state FROM sessions WHERE id=2`).Scan(&state) == nil && (state == "idle" || state == "failed")
					})
				}
			})
			var receiptState string // synchronized by ended.reached
			var endTarget workerproto.Target
			var endKey string
			transformRemote(f, func(m workerproto.Message) workerproto.Message {
				if !armed.Load() || m.Kind != "reply" || m.Target == nil {
					return m
				}
				if m.Op == "end_host" && m.Target.Session == "s-1" && m.Key == "end-"+m.Target.Run {
					if endCount.Add(1) != 1 {
						return m
					}
					var rec workerproto.Receipt
					if json.Unmarshal(m.Body, &rec) != nil {
						return m
					}
					// Actual worker end completes. Only its delivered receipt is
					// changed: a normalized uncertainty control, not the CI cause.
					if unknown {
						rec.State, rec.Result = "unknown", nil
						m.Body, _ = json.Marshal(rec)
					}
					receiptState, endTarget, endKey = rec.State, *m.Target, rec.Key
					ended.stop()
				}
				if m.Op == "bind_workspace" && m.Target.Session == "s-2" {
					bound.stop()
				}
				return m
			})
			seedRemote(t, f, 1, "reply original")
			waitFor(t, "original turn", 8*time.Second, f.has("turn_ended", 1))
			remote, err := f.run.remoteSession(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			info, err := remote.Info(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			preserved := preserveReplacementWorkspace1097(t, f.run.Remotes["build"].Root, info.Dir)
			if slept, err := f.run.Sleep(context.Background(), thread); err != nil || !slept {
				t.Fatalf("sleep: %v %v", slept, err)
			}
			var conversation string
			if err := f.st.DB.QueryRow(`SELECT agent_session_id FROM sessions WHERE id=1`).Scan(&conversation); err != nil {
				t.Fatal(err)
			}
			// Only this fake's disposable conversation marker is removed.
			if err := os.Remove(filepath.Join(f.run.Remotes["build"].Root, "conversations", conversation)); err != nil {
				t.Fatal(err)
			}
			send(t, owner(f.core), thread, "replacement1547", "reply replacement")
			submitted = true
			var stages []string
			observe := func(stage string) replacementSnapshot1547 {
				stages = append(stages, stage)
				s := snapshotReplacement1547(t, f, stage)
				if s.ReadError {
					t.Fatalf("incomplete %s attribution", stage)
				}
				return s
			}
			ingested.wait(t, "ingested")
			s := observe("ingested")
			if len(s.Sessions) != 1 || s.Sessions[0].State != "creating" || s.Replaced != 0 || len(s.Turns) != 1 || !s.Turns[0].Ended || s.Turns[0].Status != "completion" || len(s.Workspaces) != 1 {
				t.Fatalf("replacement preceded ingestion: %+v", s)
			}
			before := s
			ingested.open()
			committed.wait(t, "committed")
			s = observe("committed")
			if len(s.Sessions) != 2 || s.Sessions[0].State != "failed" || s.Sessions[1].State != "creating" || s.Sessions[1].Launch != 1 || s.Replaced != 1 || len(s.Runs) != 1 || s.Sessions[0].Seq != before.Sessions[0].Seq+1 || s.Sessions[0].Offset <= before.Sessions[0].Offset || !slices.Equal(s.Turns, before.Turns) {
				t.Fatalf("failure/replacement transaction not attributed: %+v", s)
			}
			oldRun := s.Runs[0]
			armed.Store(true)
			committed.open()
			ended.wait(t, "old-end")
			s = observe("old-end")
			if len(s.Runs) != 2 || s.Runs[1].Phase != "new" || s.Runs[1].Workspace != "" || endTarget.Run != oldRun.Run || endTarget.Session != "s-1" || endTarget.Thread != 1 {
				t.Fatalf("old-end/replacement reservation not attributed: %+v target=%+v", s, endTarget)
			}
			t.Logf("replacement1547 delivered-end target=%+v key=%s state=%s", endTarget, endKey, receiptState)
			workerEnded := slices.ContainsFunc(s.WorkerRuns, func(v replacementWorkerRun1547) bool {
				return v.Target == endTarget && v.State == "ended" && v.Workspace == oldRun.Workspace && v.StatusKnown && v.Exited && v.ExitCode == 1
			})
			receiptComplete := slices.Contains(s.Receipts, replacementReceipt1547{endTarget, "end_host", "end-" + oldRun.Run, "complete"})
			if !workerEnded || !receiptComplete || endKey != "end-"+oldRun.Run {
				t.Fatalf("actual old-end proof missing: ended=%v receipt=%v key=%s", workerEnded, receiptComplete, endKey)
			}
			ended.open()
			if unknown {
				waitFor(t, "controlled failed replacement", 8*time.Second, func() bool {
					var state string
					return f.st.DB.QueryRow(`SELECT state FROM sessions WHERE id=2`).Scan(&state) == nil && state == "failed"
				})
				s = snapshotReplacement1547(t, f, "unknown-end-retained")
				if s.ReadError || !s.UnknownEndFailure || len(s.Runs) != 2 || s.Runs[1].Workspace != "" || s.Runs[1].Phase != "new" || f.has("turn_started", 2)() || len(s.Turns) != 1 || slices.ContainsFunc(s.Receipts, func(v replacementReceipt1547) bool {
					return v.Target.Session == "s-2" && (v.Operation == "bind_workspace" || v.Operation == "start")
				}) {
					t.Fatalf("uncertainty became progress: %+v", s)
				}
				select {
				case <-bound.reached:
					t.Fatal("unknown end authorized workspace binding")
				default:
				}
				if got := replacementGap1547(stages, receiptState); got != "old-end" {
					t.Fatalf("unknown receipt gap=%q", got)
				}
			} else {
				bound.wait(t, "bound")
				s = observe("bound")
				if len(s.Runs) != 2 || s.Runs[1].Workspace != oldRun.Workspace || s.Runs[1].Previous != endTarget || !slices.Contains(s.Receipts, replacementReceipt1547{workerproto.Target{Thread: 1, Session: "s-2", Run: s.Runs[1].Run}, "bind_workspace", "bind-" + s.Runs[1].Run, "complete"}) {
					t.Fatalf("workspace transfer attribution: %+v", s)
				}
				bound.open()
				waitFor(t, "replacement turn", 10*time.Second, f.has("turn_ended", 2))
				s = observe("completed")
				if got := replacementGap1547(stages, receiptState); got != "" {
					t.Fatalf("normal replacement gap=%q", got)
				}
				if s.Replaced != 1 || counts(t, f.st)["turn_started"] != 2 || len(s.Workspaces) != 1 || s.Workspaces[0].Target.Session != "s-2" || s.Workspaces[0].Handle != before.Workspaces[0].Handle || s.Workspaces[0].Device != before.Workspaces[0].Device || s.Workspaces[0].Inode != before.Workspaces[0].Inode || len(s.Turns) != 2 || s.Turns[1].Session != 2 || s.Turns[1].Status != "completion" || !s.Turns[1].Ended {
					t.Fatalf("replacement lifecycle/workspace: %+v", s)
				}
			}
			if endCount.Load() != 1 {
				t.Fatalf("old end repeated: %d", endCount.Load())
			}
			preserved()
		})
	}
}

func TestReplacement1547MissingTransition(t *testing.T) {
	complete := []string{"ingested", "committed", "old-end", "bound", "completed"}
	for i, missing := range complete {
		stages := slices.Delete(slices.Clone(complete), i, i+1)
		if got := replacementGap1547(stages, "complete"); got != missing {
			t.Fatalf("missing %s attribution reported as %q", missing, got)
		}
	}
}

func TestReplacement1547OutOfOrderTransition(t *testing.T) {
	if got := replacementGap1547([]string{"ingested", "old-end", "committed", "bound", "completed"}, "complete"); got != "committed" {
		t.Fatalf("out-of-order attribution reported as %q", got)
	}
}
