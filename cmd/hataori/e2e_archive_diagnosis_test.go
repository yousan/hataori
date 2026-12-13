package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// The ordinary fake records successful mutations only. This test-local wrapper
// counts Post attempts too, without changing Calls or retaining message bodies.
type archiveReplySurface struct {
	*fakesurface.Driver
	mu                           sync.Mutex
	conv                         surface.Conversation
	watching                     bool
	attempted, completed, failed int
}

func (s *archiveReplySurface) watch(conv surface.Conversation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conv, s.watching = conv, true
	s.attempted, s.completed, s.failed = 0, 0, 0
}

func (s *archiveReplySurface) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	s.mu.Lock()
	watched := s.watching && conv == s.conv
	if watched {
		s.attempted++
	}
	s.mu.Unlock()
	ref, err := s.Driver.Post(ctx, conv, key, m)
	if watched {
		s.mu.Lock()
		s.completed++
		if err != nil {
			s.failed++
		}
		s.mu.Unlock()
	}
	return ref, err
}

type archiveReplyEvidence struct {
	db                    *sql.DB
	conv                  surface.Conversation
	thread, event, outbox int64
}

// High-water marks exclude the first reply and its archive failure. No clocks
// or CLI subprocesses are needed; the diagnostic reads have one shared budget.
func archiveReplyCheckpoint(t *testing.T, db *sql.DB, conv surface.Conversation) archiveReplyEvidence {
	t.Helper()
	e := archiveReplyEvidence{db: db, conv: conv}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := db.QueryRowContext(ctx, `SELECT thread_id FROM links WHERE client = ? AND channel = ? AND thread = ?`, fakeSurface, conv.Channel, conv.Thread).Scan(&e.thread); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&e.event); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM chat_outbox`).Scan(&e.outbox); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e archiveReplyEvidence) diagnose(s *archiveReplySurface) string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	state, started, ended, outbox := "unknown", "unknown", "unknown", "unknown"
	var value string
	if err := e.db.QueryRowContext(ctx, `SELECT state FROM threads WHERE id = ?`, e.thread).Scan(&value); err == nil {
		state = value
	}
	var n, done int
	// An old turn's late end cannot count as the resumed turn ending.
	if err := e.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(EXISTS (
 SELECT 1 FROM events z WHERE z.thread_id = a.thread_id AND z.pos > a.pos AND z.kind = 'turn_ended'
 AND json_extract(z.data, '$.turn') = json_extract(a.data, '$.turn'))), 0)
 FROM events a WHERE a.thread_id = ? AND a.pos > ? AND a.kind = 'turn_started'`, e.thread, e.event).Scan(&n, &done); err == nil {
		started, ended = fmt.Sprintf("%t (%d)", n > 0, n), fmt.Sprintf("%t (%d)", done > 0, done)
	}
	var states sql.NullString
	if err := e.db.QueryRowContext(ctx, `SELECT group_concat(summary, ', ') FROM (
 SELECT state || '=' || count(*) AS summary FROM chat_outbox
 WHERE client = ? AND channel = ? AND thread = ? AND id > ?
 GROUP BY state ORDER BY state LIMIT 8)`, fakeSurface, e.conv.Channel, e.conv.Thread, e.outbox).Scan(&states); err == nil {
		outbox = "none"
		if states.Valid {
			outbox = states.String
		}
	}
	s.mu.Lock()
	attempted, completed, failed := s.attempted, s.completed, s.failed
	s.mu.Unlock()
	return fmt.Sprintf("thread state=%s; after reply b injection: turn started=%s; turn ended=%s; outbox=%s; surface post attempted=%t (%d), failed=%d, in flight=%d", state, started, ended, outbox, attempted > 0, attempted, failed, attempted-completed)
}

// These are causal controls over a test-owned store and fake, not captured
// evidence of the intermittent failure or of any real chat service.
func TestArchiveReplyDiagnosis(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		turn, end, queued, fail bool
		want                    string
	}{
		{name: "no turn started", want: "thread state=asleep; after reply b injection: turn started=false (0); turn ended=false (0); outbox=none; surface post attempted=false (0), failed=0, in flight=0"},
		{name: "turn ended with no outbox entry", turn: true, end: true, want: "thread state=idle; after reply b injection: turn started=true (1); turn ended=true (1); outbox=none; surface post attempted=false (0), failed=0, in flight=0"},
		{name: "outbox entry not delivered", turn: true, end: true, queued: true, want: "thread state=idle; after reply b injection: turn started=true (1); turn ended=true (1); outbox=pending=1; surface post attempted=false (0), failed=0, in flight=0"},
		{name: "post call failed", turn: true, end: true, queued: true, fail: true, want: "thread state=idle; after reply b injection: turn started=true (1); turn ended=true (1); outbox=pending=1; surface post attempted=true (1), failed=1, in flight=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := st.DB.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 'c1', '', '', 'asleep', 0, 0), (2, 'c1', '', '', 'idle', 0, 0)`)
			conv := surface.Conversation{Channel: "c1", Thread: "archive-control"}
			exec(`INSERT INTO links (thread_id, client, channel, thread, created_at) VALUES (1, ?, ?, ?, 0)`, fakeSurface, conv.Channel, conv.Thread)
			event := func(thread int64, kind string, turn int) {
				t.Helper()
				data := map[string]any{"session": 1, "turn": turn, "by": "caller"}
				if kind == "turn_ended" {
					data["outcome"], data["background"] = "completion", 0
				}
				raw, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.Update(ctx, func(tx *store.Tx) error {
					_, err := tx.Append(ctx, control.Event{Thread: control.ThreadID(thread), Kind: control.EventKind(kind), Data: raw})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			queue := func(thread string) {
				t.Helper()
				exec(`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, created_at) VALUES (?, (SELECT max(pos) FROM events), 0, ?, ?, '{}', 'pending', 0)`, fakeSurface, conv.Channel, thread)
			}
			posts := &archiveReplySurface{Driver: fakesurface.New()}
			// Earlier turns, outbox rows and successful and failed calls must not
			// leak into the resumed turn's diagnosis.
			event(1, "turn_started", 1)
			event(1, "turn_ended", 1)
			queue(conv.Thread)
			posts.watch(conv)
			if _, err := posts.Post(ctx, conv, "before", surface.Message{Text: "a"}); err != nil {
				t.Fatal(err)
			}
			posts.Fail(fakesurface.OpPost, 1, nil)
			if _, err := posts.Post(ctx, conv, "before-failed", surface.Message{}); err == nil {
				t.Fatal("expected injected failure")
			}
			checkpoint := archiveReplyCheckpoint(t, st.DB, conv)
			posts.watch(conv)
			// An unrelated thread and an old turn ending after the checkpoint
			// must not supply the missing start/end/outbox/Post transitions.
			event(2, "turn_started", 20)
			event(2, "turn_ended", 20)
			queue("other-thread")
			event(1, "turn_ended", 1)
			if _, err := posts.Post(ctx, surface.Conversation{Channel: "c1", Thread: "other-thread"}, "other", surface.Message{}); err != nil {
				t.Fatal(err)
			}
			if tc.turn {
				exec(`UPDATE threads SET state = 'idle' WHERE id = 1`)
				event(1, "turn_started", 2)
			}
			if tc.end {
				event(1, "turn_ended", 2)
			}
			if tc.queued {
				queue(conv.Thread)
			}
			if tc.fail {
				posts.Fail(fakesurface.OpPost, 1, nil)
				if _, err := posts.Post(ctx, conv, "resumed", surface.Message{Text: "b"}); err == nil {
					t.Fatal("expected injected failure")
				}
				if calls := posts.Calls(conv); len(calls) != 1 || calls[0].Message.Text != "a" {
					t.Fatalf("Calls semantics changed: %+v", calls)
				}
			}
			if got := checkpoint.diagnose(posts); got != tc.want {
				t.Fatalf("diagnosis:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
