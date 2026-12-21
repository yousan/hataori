package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// overJSON hands the supervisor the threads as the control socket does:
// encoded and decoded, so that only what the protocol carries reaches it.
type overJSON struct{ control.API }

func (o overJSON) Threads(ctx context.Context, f control.Filter) ([]control.ThreadInfo, error) {
	ts, err := o.API.Threads(ctx, f)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(ts)
	if err != nil {
		return nil, err
	}
	var out []control.ThreadInfo
	return out, json.Unmarshal(b, &out)
}

var listedSource = []control.OutsideText{{Kind: "message", ID: "outside-message"}}

// listedFixture is a store with four threads of scope c1, each asleep, and
// their conversations, turns and output:
//
//   - #2, unmarked;
//   - #3, a conversation whose own conversation, which its title came from,
//     is marked, and which now uses a clean wake conversation, whose clean
//     turn wrote the last line;
//   - #4, whose last turn, of a wake conversation that has ended, is marked
//     and wrote the last line;
//   - #5, whose last line a marked turn wrote, before a clean last turn that
//     wrote nothing.
func listedFixture(t *testing.T) (root string, c *core.Core) {
	t.Helper()
	ctx := context.Background()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	c = listedCore(t, st)
	now := time.Now().UnixMilli()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for id, th := range map[int]struct{ kind, title, key string }{
		2: {"ordinary", "Clean work", ""},
		3: {"conversation", "MARKED-TITLE from outside", "hataori-wake-clean"},
		4: {"ordinary", "Clean title four", ""},
		5: {"ordinary", "Clean title five", ""},
	} {
		exec(`INSERT INTO threads(id,scope,key,title,repo,workspace,started_by,state,kind,created_at,updated_at) VALUES(?,'c1',?,?,'','','owner','asleep',?,?,?)`,
			id, fmt.Sprint("t", id), th.title, th.kind, now, now)
		exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,outside_key) VALUES(?,?,'fake','asleep',?,?,?)`, id, id, now, now, th.key)
	}
	if err := st.Update(ctx, func(tx *store.Tx) error {
		return store.MarkConversation(ctx, tx, 3, "", listedSource)
	}); err != nil {
		t.Fatal(err)
	}
	marked, _ := json.Marshal(listedSource)
	at := now - 100
	turn := func(session int, outside string, text string) {
		t.Helper()
		at++
		exec(`INSERT INTO turns(session_id,started_by,principal,started_at,ended_at,outside) VALUES(?,'owner','owner',?,?,?)`, session, at, at+1, outside)
		if text == "" {
			return
		}
		at++
		data, _ := json.Marshal(map[string]any{"final": true, "session": session, "text": text})
		if err := st.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.Append(ctx, control.Event{Thread: control.ThreadID(session), Scope: "c1", Time: time.UnixMilli(at), Kind: "text", Data: data})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	turn(2, "[]", "all clean")
	turn(3, "[]", "clean wake output")
	turn(4, "[]", "earlier clean output")
	turn(4, string(marked), "MARKED-OUTPUT of the wake")
	turn(5, string(marked), "MARKED-EARLIER output")
	turn(5, "[]", "")
	return root, c
}

func listedCore(t *testing.T, st *store.Store) *core.Core {
	t.Helper()
	t.Cleanup(func() { st.Close() })
	c := &core.Core{Store: st, Log: slog.New(slog.DiscardHandler)}
	c.Machine = &session.Machine{Store: st, Now: time.Now}
	c.People = people.New([]people.Person{{Name: "sv", IDs: []string{ID("c1")}}}, "owner", map[string][]string{"c1": {"sv"}})
	c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	return c
}

func listedMCP(c *core.Core) *MCP {
	caller := control.Caller{From: ID("c1"), Scopes: []string{"c1"}, May: control.OpRead}
	return &MCP{Scope: "c1", Dial: func() (control.API, error) { return overJSON{c.As(caller)}, nil }}
}

// list_threads lists a thread that text from outside marks by number, state
// and kind alone, from the marks the daemon reads from its store: also after
// a restart, and also when only the conversation its title came from is
// marked. An unmarked thread is listed in full (#2249).
func TestListThreadsWithholdsMarkedThreads(t *testing.T) {
	ctx := context.Background()
	root, c := listedFixture(t)
	// #3's current conversation and last turn are clean: only its title's
	// conversation withholds it.
	ts, err := overJSON{c.As(control.Caller{From: ID("c1"), Scopes: []string{"c1"}, May: control.OpRead})}.Threads(ctx, control.Filter{Scope: "c1", Thread: 3})
	if err != nil || len(ts) != 1 || len(ts[0].Outside) != 0 || len(ts[0].LastOutside) != 0 || len(ts[0].LastTextOutside) != 0 || len(ts[0].TitleOutside) == 0 {
		t.Fatalf("thread #3 is not marked by its title's conversation alone: %+v, %v", ts, err)
	}
	check := func(when string, c *core.Core) {
		t.Helper()
		for _, args := range []string{`{}`, `{"state":"all"}`} {
			text, isErr := call(t, listedMCP(c), ToolList, args)
			if isErr {
				t.Fatalf("%s: list_threads %s: %s", when, args, text)
			}
			if strings.Contains(text, "MARKED") || strings.Contains(text, "Clean title") {
				t.Errorf("%s: list_threads %s shows a marked thread's text:\n%s", when, args, text)
			}
			line := map[string]string{}
			for _, l := range strings.Split(text, "\n") {
				if n, _, ok := strings.Cut(l, " "); ok && strings.HasPrefix(n, "#") {
					line[n] = l
				}
			}
			for n, kind := range map[string]string{"#3": "conversation", "#4": "ordinary", "#5": "ordinary"} {
				if want := n + " asleep, kind " + kind + "; " + listWithheld; line[n] != want {
					t.Errorf("%s: list_threads %s lists %s as %q, want %q", when, args, n, line[n], want)
				}
			}
			if l := line["#2"]; !strings.HasPrefix(l, `#2 asleep "Clean work", started by `) || !strings.HasSuffix(l, "; repository (none), agent fake, model (none), effort (none); last: all clean") {
				t.Errorf("%s: list_threads %s lists the unmarked thread as %q", when, args, l)
			}
		}
	}
	check("at first", c)
	if err := c.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	check("after a restart", listedCore(t, st))
}

// Unlike read_thread, listing a marked producer withholds its text and
// leaves the caller's conversation marks exactly as they were.
func TestListThreadsDoesNotMarkReader(t *testing.T) {
	for _, alreadyMarked := range []bool{false, true} {
		t.Run(fmt.Sprintf("already-marked=%t", alreadyMarked), func(t *testing.T) {
			s := readSessions(t, t.TempDir())
			readFixture(t, s, true)
			var want []control.OutsideText
			if alreadyMarked {
				want = []control.OutsideText{{Kind: "file", ID: "earlier-read"}}
				if err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
					return store.MarkConversation(context.Background(), tx, 1, "", want)
				}); err != nil {
					t.Fatal(err)
				}
			}
			m := &MCP{Scope: "c1", Dial: func() (control.API, error) { return s.API("c1", 1), nil }}
			for _, args := range []string{`{}`, `{"state":"all"}`} {
				out, isErr := call(t, m, ToolList, args)
				if isErr {
					t.Fatal(out)
				}
				var worker string
				for _, line := range strings.Split(out, "\n") {
					if strings.HasPrefix(line, "#2 ") {
						worker = line
					}
				}
				if worker != "#2 idle, kind ordinary; "+listWithheld {
					t.Fatalf("list_threads %s gave retained text or lost the worker: %q", args, worker)
				}
				if marks := readerMarks(t, s); !slices.Equal(marks, want) {
					t.Fatalf("list_threads %s changed reader marks: %v, want %v", args, marks, want)
				}
			}
		})
	}
}

// The reader answers only the producers of its own listing, and a thread
// of another scope gets no metadata.
func TestListedProvenanceRefusesOtherProducers(t *testing.T) {
	ctx := context.Background()
	th := control.ThreadInfo{ID: 7, Scope: "c1", Kind: control.KindOrdinary, State: control.Idle, Title: "Work", Turns: 2}
	if e := listedEntry(ctx, "c1", 1, th); e.Metadata == nil || e.Metadata.Title != "Work" {
		t.Fatalf("an unmarked thread lost its metadata: %+v", e)
	}
	other := th
	other.Scope = "c2"
	if e := listedEntry(ctx, "c1", 1, other); e.Metadata != nil {
		t.Fatalf("a thread of another scope was listed in full: %+v", e)
	}
	source, read := listedProvenance("c1", 1, th)
	q := threadListProvenanceQuery{Snapshot: source.Snapshot, Role: threadListTitle, Producer: source.LastTurn}
	if _, err := read(ctx, q); err == nil {
		t.Fatal("the reader answered for another role's producer")
	}
	q = threadListProvenanceQuery{Snapshot: source.Snapshot, Role: threadListTitle, Producer: source.Title}
	q.Snapshot.Revision++
	if _, err := read(ctx, q); err == nil {
		t.Fatal("the reader answered for another listing")
	}
}
