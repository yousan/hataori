package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Repeat an actual captured, ignored metadata record, padding only JSON
// whitespace. Large fixtures stay generated rather than storing 65 MiB in Git.
func largeCapturedSource(t *testing.T, path string) int64 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(captures, "plain/transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	line := bytes.SplitN(raw, []byte("\n"), 2)[0]
	padded := append(append([]byte{}, line...), bytes.Repeat([]byte(" "), (1<<20)-len(line)-1)...)
	padded = append(padded, '\n')
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for range 65 {
		if _, err := f.Write(padded); err != nil {
			t.Fatal(err)
		}
	}
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

func TestLargeSourceCommitsBoundedProgress(t *testing.T) {
	for _, followed := range []bool{false, true} {
		name := "events"
		if followed {
			name = "followed"
		}
		t.Run(name, func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			var prompt struct{ Prompt string }
			if err := json.Unmarshal([]byte(captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)), &prompt); err != nil {
				t.Fatal(err)
			}
			first, _ := json.Marshal(firstInput{Principal: "owner", Key: "initial", Text: prompt.Prompt})
			if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='creating',first_input=? WHERE id=1`, string(first)); err != nil {
				t.Fatal(err)
			}
			x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)))
			b := x.r.read(x.lv)
			if b.err != nil {
				t.Fatal(b.err)
			}
			initial, err := x.r.commit(x.lv, b)
			if err != nil || initial == nil {
				t.Fatalf("first input: %+v, %v", initial, err)
			}
			x.lv.offset, x.lv.files = b.offset, b.files
			a, err := x.r.codecInput(x.lv, agent.Input{ID: firstInputID, Text: initial.Text})
			if err != nil {
				t.Fatal(err)
			}
			// A fake holder accepts the paste, without starting any process.
			if err := x.r.markWritten(x.lv, a.Inputs, a.InputText); err != nil {
				t.Fatal(err)
			}
			x.hooks(hookLine("prompt", captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)))
			if followed {
				x.r.step(x.lv)
			}
			if x.lv.readErr != nil {
				t.Fatal(x.lv.readErr)
			}
			path := filepath.Join(x.lv.dir, host.EventsFile)
			previous := x.lv.offset
			if followed {
				path = filepath.Join(x.lv.dir, "transcript.jsonl")
				previous = x.lv.files[path]
			}
			target := largeCapturedSource(t, path)
			transcript, err := os.ReadFile(filepath.Join(captures, "plain/transcript.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(filepath.Join(x.lv.dir, "transcript.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write(transcript); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			x.hooks(hookLine("stop", captured(t, "plain/hooks/03-Stop.json", nil)))
			var all []string
			for i := 0; i < 4; i++ {
				x.r.step(x.lv)
				if x.lv.readErr != nil {
					t.Fatalf("step %d: %v", i, x.lv.readErr)
				}
				var offset int64
				if followed {
					err = x.r.Store.DB.QueryRow(`SELECT offset FROM session_files WHERE session_id=1 AND path=?`, path).Scan(&offset)
				} else {
					err = x.r.Store.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=1`).Scan(&offset)
				}
				if err != nil {
					t.Fatal(err)
				}
				if previous < target && offset <= previous {
					t.Fatalf("step %d made no durable progress: %d -> %d", i, previous, offset)
				}
				if i == 0 && (offset >= target || offset-previous > 64<<20) {
					t.Fatalf("first prefix not bounded: %d -> %d (target %d)", previous, offset, target)
				}
				var ended int
				if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='turn_ended'`).Scan(&ended); err != nil {
					t.Fatal(err)
				}
				if followed && i == 0 && ended != 0 {
					t.Fatal("stop hook overtook unread transcript")
				}
				var first string
				if err := x.r.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=1`).Scan(&first); err != nil {
					t.Fatal(err)
				}
				if first != "" {
					t.Fatal("the bounded prefix lost the first input acknowledgement")
				}
				previous = offset
				if ended != 0 {
					break
				}
			}
			rows, err := x.r.Store.DB.Query(`SELECT kind FROM events ORDER BY pos`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var k string
				if err := rows.Scan(&k); err != nil {
					t.Fatal(err)
				}
				all = append(all, k)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			var ended int
			if err := x.r.Store.DB.QueryRow(`SELECT count(ended_at) FROM turns WHERE session_id=1`).Scan(&ended); err != nil {
				t.Fatal(err)
			}
			if ended != 1 || previous < target {
				t.Fatalf("ended turns=%d offset=%d target=%d events=%v", ended, previous, target, all)
			}
		})
	}
}

// Exercise line boundaries and the session-visible refusal without a host,
// provider, tmux server or process. Domain bytes test framing, not a codec.
func TestSourceBatchLineBoundaries(t *testing.T) {
	for _, prefix := range []bool{false, true} {
		t.Run(map[bool]string{false: "oversized", true: "prefix-before-oversized"}[prefix], func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			path := filepath.Join(x.lv.dir, host.EventsFile)
			data := bytes.Repeat([]byte("x"), (64<<20)+1)
			if prefix {
				data = append([]byte("{}\n"), data...)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			off := int64(0)
			if prefix {
				ls, end, proof, err := x.r.readLines(x.lv, "", off)
				if err != nil || len(ls) != 1 || end != 3 || !proof.more {
					t.Fatalf("prefix: lines=%d end=%d more=%v err=%v", len(ls), end, proof.more, err)
				}
				off = end
			}
			_, end, _, err := x.r.readLines(x.lv, "", off)
			if err == nil || end != off || !strings.Contains(err.Error(), "line exceeding the 64 MiB") {
				t.Fatalf("end=%d err=%v", end, err)
			}
			x.lv.offset, x.lv.ready = off, true
			x.r.step(x.lv)
			if !errors.Is(x.lv.readErr, errSourceLineTooLong) {
				t.Fatalf("step lost framing error: %v", x.lv.readErr)
			}
			var visible string
			if err := x.r.Store.DB.QueryRow(`SELECT io_error FROM sessions WHERE id=1`).Scan(&visible); err != nil {
				t.Fatal(err)
			}
			if visible == "" {
				t.Fatal("oversized line failed silently")
			}
		})
	}
}

type countedSourceRead struct {
	machineio.Session
	bytes int
}

func (s *countedSourceRead) Read(ctx context.Context, src machineio.Source, off int64, limit int) (machineio.Range, error) {
	b, err := s.Session.Read(ctx, src, off, limit)
	s.bytes += len(b.Data)
	return b, err
}

func TestSourceReadRetainsIncompleteSuffix(t *testing.T) {
	x := newReader(t, claudeCodec(t))
	path := filepath.Join(x.lv.dir, host.EventsFile)
	// A line exactly at the bound is accepted, and the incomplete suffix is
	// left at its start, including when it straddles a protocol chunk.
	data := append(bytes.Repeat([]byte(" "), (64<<20)-1), '\n', 'x')
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	src := &countedSourceRead{Session: &machineio.Local{Dir: x.lv.dir}}
	x.lv.io, x.lv.sources = src, map[string]machineio.Source{}
	ls, end, proof, err := x.r.readLines(x.lv, "", 0)
	if err != nil || len(ls) != 1 || end != 64<<20 || !proof.more || src.bytes != (64<<20)+1 {
		t.Fatalf("lines=%d end=%d more=%v bytes=%d err=%v", len(ls), end, proof.more, src.bytes, err)
	}
	ls, end, _, err = x.r.readLines(x.lv, "", end)
	if err != nil || len(ls) != 0 || end != 64<<20 {
		t.Fatalf("incomplete suffix: lines=%d end=%d err=%v", len(ls), end, err)
	}
}

func TestLargeSourcePreservesFirstInputRecovery(t *testing.T) {
	x := storedReader(t, claudeCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	first, _ := json.Marshal(firstInput{Principal: "owner", Key: "initial", Text: "unacknowledged", Sent: true})
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=1`, string(first)); err != nil {
		t.Fatal(err)
	}
	x.lv.resend = true // local restart or warmPending reconstruction
	largeCapturedSource(t, filepath.Join(x.lv.dir, host.EventsFile))
	for i := 0; i < 2; i++ {
		b := x.r.read(x.lv)
		if b.err != nil {
			t.Fatal(b.err)
		}
		f, err := x.r.commit(x.lv, b)
		if err != nil {
			t.Fatal(err)
		}
		x.lv.offset, x.lv.files = b.offset, b.files
		if i == 0 {
			if !b.more || f != nil || !x.lv.resend {
				t.Fatalf("prefix consumed first-input recovery: more=%v first=%+v resend=%v", b.more, f, x.lv.resend)
			}
		} else if b.more || f == nil || f.Text != "unacknowledged" || !f.Sent || f.Written {
			t.Fatalf("drained recovery did not rehand the intact first input: more=%v first=%+v", b.more, f)
		}
	}
}

// The callback is a domain fake, while the large source uses captured bytes.
type sourceBatchTicker struct {
	agent.Codec
	ticks int
}

func (c *sourceBatchTicker) Tick(time.Time) agent.Actions {
	c.ticks++
	return agent.Actions{Events: []agent.Event{{Kind: agent.TurnEnded, Reason: agent.NotDelivered}}}
}

func TestLargeSourceDefersLiveDecisions(t *testing.T) {
	x := storedReader(t, claudeCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	x.r.StartTimeout = time.Second
	x.lv.started = time.Now().Add(-time.Hour)
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='creating' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	largeCapturedSource(t, filepath.Join(x.lv.dir, host.EventsFile))
	x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)))
	ticker := &sourceBatchTicker{Codec: x.lv.codec}
	x.lv.codec = ticker
	x.r.step(x.lv)
	var state string
	if err := x.r.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "creating" || !x.lv.readMore {
		t.Fatalf("startup deadline overtook retained ready: state=%s more=%v", state, x.lv.readMore)
	}
	if a := x.r.tickCodec(x.lv); len(a.Events) != 0 || ticker.ticks != 0 {
		t.Fatal("codec deadline overtook retained output")
	}
	x.r.checkIdle(x.lv)
	x.r.step(x.lv)
	if err := x.r.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "idle" || x.lv.readMore {
		t.Fatalf("ready not drained: state=%s more=%v", state, x.lv.readMore)
	}
	x.r.tickCodec(x.lv)
	if ticker.ticks != 1 {
		t.Fatal("codec clock did not resume after draining")
	}
}

func TestSourceOversizedRemoteLineStaysSessionLocal(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "gone"}[gone], func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			ctx := context.Background()
			if err := x.r.Store.SyncMachines(ctx, []store.MachineBinding{{Key: "build", SSH: "fixture", Root: "/fixture"}}); err != nil {
				t.Fatal(err)
			}
			x.lv.id = 2
			for _, q := range []string{`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,machine) VALUES(2,'s','remote','owner','running',1,1,'build')`, `INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,2,'test','running',1,1)`, `INSERT INTO session_machine_runs(session_id,machine,run,workspace,agent_config,phase) VALUES(2,'build','original','handle','default','running')`, `INSERT INTO machine_inventory(machine,thread_id,session,run,state) VALUES('build',2,'s-2','original','running')`} {
				if _, err := x.r.Store.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if gone {
				if _, err := x.r.Store.DB.Exec(`UPDATE machine_inventory SET state='gone'`); err != nil {
					t.Fatal(err)
				}
			}
			failures := 0
			x.r.AwayEnabled = true
			x.r.Remotes = map[string]RemoteMachine{"build": {Connection: func() Connection { return Connection{Connected: true, Token: "verified"} }, Failed: func(error) { failures++ }}}
			x.lv.remote, x.lv.ready = true, true
			// This stand-in uses only this test's files, never a worker pathname.
			x.lv.io = &machineio.Local{Dir: x.lv.dir}
			x.lv.sources = map[string]machineio.Source{}
			if err := os.WriteFile(filepath.Join(x.lv.dir, host.EventsFile), bytes.Repeat([]byte("x"), (64<<20)+1), 0600); err != nil {
				t.Fatal(err)
			}
			// The framing refusal ends the session visibly (#1831), never
			// as a silent exit or a transport failure of the machine.
			if x.r.step(x.lv) {
				t.Fatal("framing refusal left the session followed")
			}
			var state, visible string
			if err := x.r.Store.DB.QueryRow(`SELECT state, io_error FROM sessions WHERE id=2`).Scan(&state, &visible); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(x.lv.readErr, errSourceLineTooLong) || state == "running" || visible == "" || failures != 0 {
				t.Fatalf("error=%v state=%s visible=%q transport failures=%d", x.lv.readErr, state, visible, failures)
			}
		})
	}
}

func TestLargeSourceDefersAbsentReceiptReplay(t *testing.T) {
	f := newDeferredProgress(t, "approval_accept", agent.AllowAll)
	f.queueCrash("deferred frozen")
	largeCapturedSource(t, filepath.Join(f.x.lv.dir, host.EventsFile))
	f.append(nativeApproval(t, "approval_accept"))
	if !f.x.r.step(f.x.lv) || !f.x.lv.readMore {
		t.Fatal("expected a retained prefix")
	}
	if f.p.count() != 0 || f.p.ordinaryCount() != 0 {
		t.Fatal("absent deferred write overtook unread native progress", f.p.count(), f.p.ordinaryCount())
	}
	f.x.r.step(f.x.lv)
	if f.p.count() != 0 || f.p.ordinaryCount() != 1 {
		t.Fatal("draining lost ordinary progress or replayed a stale deferred write", f.p.count(), f.p.ordinaryCount())
	}
}
