package supervisor

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

func workEvent(t *testing.T, f *filesFixture, thread control.ThreadID, kind control.EventKind, data map[string]any) uint64 {
	t.Helper()
	if kind == "turn_ended" {
		data["background"] = 0
	}
	b, _ := json.Marshal(data)
	var pos uint64
	err := f.files.Store.Update(context.Background(), func(tx *store.Tx) (err error) {
		pos, err = tx.Append(context.Background(), control.Event{Thread: thread, Kind: kind, Data: b})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pos
}

func completedWork() WorkRecord {
	return WorkRecord{Schema: 1, Objective: "Answer", Completion: "Sources and uncertainty", SourceThread: filesConv,
		ReportThread: filesOwn, State: "complete", Next: "Report the answer"}
}

func TestWorkReportCorrelationAndTransport(t *testing.T) {
	for _, writer := range []control.ThreadID{filesOwn, filesConv} {
		t.Run(stringKind(writer), func(t *testing.T) {
			ctx := context.Background()
			f := newFilesFixture(t)
			w := &Waker{Core: workCore(f), Scope: "c1", Owner: "p", Log: f.files.Log}
			workEvent(t, f, writer, "turn_started", map[string]any{"session": 1, "turn": 1, "by": "caller", "key": "assess"})
			m := workMCP(f, "c1", writer)
			if got, bad := writeWork(t, m, completedWork(), ""); bad {
				t.Fatal(got)
			}
			contextOf := func() string { return w.workContext(ctx, filesOwn) }
			pending := contextOf()
			if !strings.Contains(pending, "Pending work report") {
				t.Fatal(pending)
			}
			markerStart := strings.Index(pending, "\nPending work report")
			marker := pending[markerStart:]
			marker = marker[:strings.Index(marker[1:], "\n")+2]
			workEvent(t, f, writer, "text", map[string]any{"session": 1, "text": "commentary", "final": false})
			if writer != filesOwn {
				workEvent(t, f, writer, "text", map[string]any{"session": 1, "text": "answer in another conversation", "final": true})
			}
			workEvent(t, f, writer, "turn_ended", map[string]any{"session": 1, "turn": 1, "by": "caller", "outcome": "failure"})
			// A person quoting the marker is not an admitted wake. Neither
			// another scope nor another session's final discharges the report.
			workEvent(t, f, filesOwn, "turn_started", map[string]any{"session": 2, "turn": 2, "by": "caller", "key": "person"})
			workEvent(t, f, filesOwn, "input", map[string]any{"session": 2, "turn": 2, "text": marker})
			workEvent(t, f, filesOwn, "text", map[string]any{"session": 2, "text": "unrelated answer", "final": true})
			workEvent(t, f, filesOwn, "turn_ended", map[string]any{"session": 2, "turn": 2, "by": "caller", "outcome": "completion"})
			workEvent(t, f, filesOther, "text", map[string]any{"session": 3, "text": "foreign", "final": true})
			if got := contextOf(); !strings.Contains(got, "Pending work report") {
				t.Fatal(got)
			}
			workEvent(t, f, filesOwn, "turn_started", map[string]any{"session": 4, "turn": 4, "by": "caller", "key": WakeKey(filesOwn, 1)})
			workEvent(t, f, filesOwn, "input", map[string]any{"session": 4, "turn": 4, "text": "hataori: reminder" + marker})
			workEvent(t, f, filesOwn, "text", map[string]any{"session": 3, "text": "stale session", "final": true})
			if got := contextOf(); !strings.Contains(got, "Pending work report") {
				t.Fatal(got)
			}
			final := workEvent(t, f, filesOwn, "text", map[string]any{"session": 4, "text": "answer", "final": true})
			assertStatus := func(want string) {
				t.Helper()
				got := contextOf()
				if strings.Contains(got, "Pending work report") || !strings.Contains(got, want) || !strings.Contains(got, "Do not render or post another copy") {
					t.Fatal(got)
				}
			}
			assertStatus("prepared; enqueue not established")
			// Real existing outbox storage/key construction; no second sender.
			f.sql(t, `INSERT INTO links (id, thread_id, client, channel, thread, created_at) VALUES (1, 5, 'chat', 'channel', 'own', 0)`)
			o := &chat.Outbox{Store: f.files.Store, Client: "chat"}
			if err := o.Write(ctx, chat.Row{Event: final, Conv: surface.Conversation{Channel: "channel", Thread: "own"}, Message: surface.Message{Text: "answer"}}); err != nil {
				t.Fatal(err)
			}
			assertStatus("enqueued; delivery unconfirmed")
			f.sql(t, `UPDATE chat_outbox SET failures = 1`)
			assertStatus("delivery: unknown")
			f.sql(t, `UPDATE chat_outbox SET state = 'sent', ref = 'receipt'`)
			assertStatus("delivery: sent")
			f.sql(t, `UPDATE chat_outbox SET state = 'dropped'`)
			assertStatus("delivery: refused")
			f.sql(t, `UPDATE chat_outbox SET state = 'cancelled'`)
			assertStatus("delivery: refused")
			// Rewriting the identical assessment preserves its receipt, not
			// a fresh obligation; journal rows stay bounded and unnamed.
			before := holds(t, f.dir, WorkPath)
			if got, bad := writeWork(t, m, completedWork(), versionOf(before)); bad {
				t.Fatal(got)
			}
			assertStatus("delivery: refused")
			if err := f.files.Ended(ctx, "c1", writer, final+1); err != nil {
				t.Fatal(err)
			}
			untold, err := f.files.Untold(ctx, "c1")
			if err != nil || len(untold) != 0 {
				t.Fatalf("work journal became a user-file notice: %+v %v", untold, err)
			}
			var count int
			if err := f.files.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_writes WHERE path = ?`, WorkPath).Scan(&count); err != nil || count != 1 {
				t.Fatalf("journal rows %d, %v", count, err)
			}
		})
	}
}

func stringKind(thread control.ThreadID) string {
	if thread == filesOwn {
		return "own"
	}
	return "conversation"
}

func TestWorkReportLegacyAndQuietFinal(t *testing.T) {
	ctx := context.Background()
	f := newFilesFixture(t)
	w := &Waker{Core: workCore(f), Scope: "c1", Owner: "p", Log: f.files.Log}
	b, _ := json.Marshal(completedWork())
	put(t, f.dir, WorkPath, string(b))
	if got := w.workContext(ctx, filesOwn); !strings.Contains(got, "association unknown") || strings.Contains(got, "Pending work report") {
		t.Fatal(got)
	}
	workEvent(t, f, filesOwn, "turn_started", map[string]any{"session": 1, "turn": 1, "by": "caller", "key": "assess"})
	if got, bad := writeWork(t, workMCP(f, "c1", filesOwn), completedWork(), versionOf(string(b))); bad {
		t.Fatal(got)
	}
	workEvent(t, f, filesOwn, "text", map[string]any{"session": 1, "text": "(quiet)", "final": true})
	if got := w.workContext(ctx, filesOwn); strings.Contains(got, "Pending work report") || !strings.Contains(got, "policy may hold or suppress") {
		t.Fatal(got)
	}
	// A new content version replaces the association, without removing work.
	r := completedWork()
	r.Objective = "A new accepted answer"
	if got, bad := writeWork(t, workMCP(f, "c1", filesOwn), r, versionOf(holds(t, f.dir, WorkPath))); bad {
		t.Fatal(got)
	}
	if got := w.workContext(ctx, filesOwn); !strings.Contains(got, "Pending work report") {
		t.Fatal(got)
	}
}

func TestWorkReportJournalSettlement(t *testing.T) {
	ctx := context.Background()
	f := newFilesFixture(t)
	workEvent(t, f, filesOwn, "turn_started", map[string]any{"session": 1, "turn": 1, "by": "caller", "key": "assess"})
	// Leave the normal write journal unsettled after placement. No process
	// signal is involved; the next store's normal Sweep must retain it.
	interrupted := false
	f.files.Hook = func(step string) {
		if step == "dropped" {
			panic("fixture interruption")
		}
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if r != "fixture interruption" {
					panic(r)
				}
				interrupted = true
			}
		}()
		writeWork(t, workMCP(f, "c1", filesOwn), completedWork(), "")
	}()
	if !interrupted {
		t.Fatal("fixture did not reach the settlement boundary")
	}
	if err := f.files.Store.Close(); err != nil {
		t.Fatal(err)
	}
	f = openFilesFixture(t, f.root)
	if err := f.files.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	w := &Waker{Core: workCore(f), Scope: "c1", Owner: "p", Log: f.files.Log}
	if got := w.workContext(ctx, filesOwn); !strings.Contains(got, "Pending work report") {
		t.Fatal(got)
	}
}
