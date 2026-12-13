package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// postFacts names every step on the way to a post, each as yes, no or
// unknown, for each way the post can go missing.
func TestPostFactsSayWhichStepIsMissing(t *testing.T) {
	t.Parallel()
	conv := surface.Conversation{Channel: "c1", Thread: "t-2"}
	post := func(text string) fakesurface.Call {
		return fakesurface.Call{Op: fakesurface.OpPost, Message: surface.Message{Text: text}}
	}
	linked := []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 'c1', 'k', 'p', 'idle', 0, 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, created_at) VALUES (1, '` + fakeSurface + `', 'c1', 't-2', 0)`,
		`INSERT INTO sessions (thread_id, agent, state, created_at, updated_at) VALUES (1, 'fake', 'idle', 0, 0)`,
		`INSERT INTO events (scope, thread, thread_id, time, kind, data) VALUES ('c1', '', 1, 0, 'turn_started', '{}')`,
	}
	for _, tc := range []struct {
		name  string
		rows  []string
		calls []fakesurface.Call
		want  string
	}{
		{
			name: "no thread",
			want: "thread linked: no; session: unknown; turn_started: unknown; turn_ended: unknown; " +
				"outbox row for the reply: no; posts in the conversation: no",
		},
		{
			name: "turn ended but no post",
			rows: append(linked[:len(linked):len(linked)],
				`INSERT INTO events (scope, thread, thread_id, time, kind, data) VALUES ('c1', '', 1, 0, 'turn_ended', '{}')`,
				`INSERT INTO chat_outbox (client, event, part, channel, thread, message, created_at, link)
					VALUES ('`+fakeSurface+`', 2, 0, 'c1', 't-2', '{"text":"second"}', 0, 1)`),
			want: "thread linked: yes (#1); session: yes; turn_started: yes; turn_ended: yes; " +
				"outbox row for the reply: yes (pending); posts in the conversation: no",
		},
		{
			name: "post recorded with other text",
			rows: append(linked[:len(linked):len(linked)],
				`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, created_at, link)
					VALUES ('`+fakeSurface+`', 1, 0, 'c1', 't-2', '{"text":"The turn failed: the agent crashed."}', 'sent', 0, 1)`),
			calls: []fakesurface.Call{post("reply second"), {Op: fakesurface.OpEdit}, post("The turn failed: the agent crashed, and then some more.")},
			want: "thread linked: yes (#1); session: yes; turn_started: yes; turn_ended: no; outbox row for the reply: no; " +
				`posts in the conversation: yes ("reply second", "The turn failed: the agent crashed, and …")`,
		},
		{
			name: "no session yet",
			rows: linked[:2],
			want: "thread linked: yes (#1); session: no; turn_started: no; turn_ended: no; " +
				"outbox row for the reply: no; posts in the conversation: no",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := openStore(t)
			for _, q := range tc.rows {
				if _, err := st.DB.Exec(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			if got := postFacts(st.DB, fakeSurface, conv, tc.calls, "second"); got != tc.want {
				t.Fatalf("postFacts:\n got %s\nwant %s", got, tc.want)
			}
		})
	}

	// A database that cannot be read: every fact from it is unknown.
	st := openStore(t)
	st.Close()
	want := "thread linked: unknown; session: unknown; turn_started: unknown; turn_ended: unknown; " +
		`outbox row for the reply: unknown; posts in the conversation: yes ("second?")`
	if got := postFacts(st.DB, fakeSurface, conv, []fakesurface.Call{post("second?")}, "second"); got != want {
		t.Fatalf("postFacts of a closed database:\n got %s\nwant %s", got, want)
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(store.File)), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}
