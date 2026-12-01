package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

type noticeFixture struct {
	n    *Notices
	in   surface.Inbound
	root string
}

func newNoticeFixture(t *testing.T) *noticeFixture {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	c := &core.Core{Store: st, Scopes: map[string]core.Scope{
		"c1": {Enabled: true, Owner: "chat"}, "c2": {Enabled: true, Owner: "chat"},
	}, People: people.New([]people.Person{
		{Name: "owner", IDs: []string{"chat:o"}},
		{Name: "member", IDs: []string{"chat:m"}},
		{Name: "elsewhere", IDs: []string{"chat:e"}},
	}, "owner", map[string][]string{"c1": {"member"}, "c2": {"elsewhere"}})}
	t.Cleanup(func() { c.Store.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, created_at, updated_at) VALUES
			(1, 'c1', 'old', 'owner', 'closed', 1, 'supervisor', 0, 0),
			(2, 'c1', 'own', 'owner', 'idle', 1, 'supervisor', 0, 0),
			(3, 'c1', 'worker', 'owner', 'idle', 0, 'ordinary', 0, 0),
			(4, 'c1', 'conversation', 'owner', 'idle', 1, 'conversation', 0, 0),
			(5, 'c2', 'own2', 'owner', 'idle', 1, 'supervisor', 0, 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, created_at, opened) VALUES
			(1, 'chat', 'c1', 'old', 0, 1), (2, 'chat', 'c1', 'own', 0, 1),
			(3, 'chat', 'c1', 'worker', 0, 1), (4, 'chat', 'c1', 'conversation', 0, 1),
			(5, 'chat', 'c2', 'own2', 0, 1), (2, 'chat', 'c1', 'linked', 0, 0),
			(2, 'chat', 'mirror', 'shown', 0, 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return &noticeFixture{root: root, n: &Notices{Core: c, Prefixes: map[string]string{"c1": "NOTICE: "}},
		in: surface.Inbound{Ref: surface.MessageRef{Conv: surface.Conversation{Channel: "c1", Thread: "own"}, ID: "msg"},
			Author: surface.Author{Kind: surface.Person, ID: "m", Name: "not the configured name"},
			Text:   " \t\u3000NOTICE: update", Time: time.Date(2026, 1, 2, 3, 4, 5, 123000000, time.FixedZone("offset", 3600))}}
}

func (f *noticeFixture) accept(t *testing.T) (QueuedNotice, bool, error) {
	t.Helper()
	var notice QueuedNotice
	var ok bool
	err := f.n.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		var err error
		notice, ok, err = f.n.AcceptTx(context.Background(), tx, "c1", "chat", f.in)
		return err
	})
	return notice, ok, err
}

func (f *noticeFixture) pending(t *testing.T, scope string) []QueuedNotice {
	t.Helper()
	var notices []QueuedNotice
	err := f.n.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		var err error
		notices, err = f.n.PendingTx(context.Background(), tx, scope)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return notices
}

func TestNoticeAcceptanceAndRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*noticeFixture)
		want   bool
	}{
		"member":                 {func(*noticeFixture) {}, true},
		"owner":                  {func(f *noticeFixture) { f.in.Author.ID = "o" }, true},
		"exact trailing space":   {func(f *noticeFixture) { f.in.Text = "NOTICE:update" }, false},
		"case sensitive":         {func(f *noticeFixture) { f.in.Text = "notice: update" }, false},
		"not at start":           {func(f *noticeFixture) { f.in.Text = "x NOTICE: update" }, false},
		"empty message":          {func(f *noticeFixture) { f.in.Text = "" }, false},
		"unset prefix":           {func(f *noticeFixture) { f.n.Prefixes = nil }, false},
		"empty prefix":           {func(f *noticeFixture) { f.n.Prefixes["c1"] = "" }, false},
		"other scope prefix":     {func(f *noticeFixture) { f.n.Prefixes = map[string]string{"c2": "NOTICE: "} }, false},
		"guest with owner name":  {func(f *noticeFixture) { f.in.Author.ID, f.in.Author.Name = "guest", "owner" }, false},
		"other scope person":     {func(f *noticeFixture) { f.in.Author.ID = "e" }, false},
		"bot with member id":     {func(f *noticeFixture) { f.in.Author.Kind = surface.Bot }, false},
		"webhook with member id": {func(f *noticeFixture) { f.in.Author.Kind = surface.Webhook }, false},
		"service":                {func(f *noticeFixture) { f.in.Service = true }, false},
		"direct":                 {func(f *noticeFixture) { f.in.Direct = true }, false},
		"unidentified":           {func(f *noticeFixture) { f.in.Ref.ID = "" }, false},
		"channel message":        {func(f *noticeFixture) { f.in.Ref.Conv.Thread = "" }, false},
		"old supervisor":         {func(f *noticeFixture) { f.in.Ref.Conv.Thread = "old" }, false},
		"worker":                 {func(f *noticeFixture) { f.in.Ref.Conv.Thread = "worker" }, false},
		"conversation":           {func(f *noticeFixture) { f.in.Ref.Conv.Thread = "conversation" }, false},
		"additional link":        {func(f *noticeFixture) { f.in.Ref.Conv.Thread = "linked" }, false},
		"shown elsewhere":        {func(f *noticeFixture) { f.in.Ref.Conv = surface.Conversation{Channel: "mirror", Thread: "shown"} }, false},
		"disabled scope":         {func(f *noticeFixture) { f.n.Core.Scopes["c1"] = core.Scope{Owner: "chat"} }, false},
		"wrong client":           {func(f *noticeFixture) { f.n.Core.Scopes["c1"] = core.Scope{Enabled: true, Owner: "other"} }, false},
		"no directory":           {func(f *noticeFixture) { f.n.Core.People = nil }, false},
		"removed supervisor": {func(f *noticeFixture) {
			if _, err := f.n.Core.Store.DB.Exec(`UPDATE threads SET state = 'removed' WHERE id = 2`); err != nil {
				t.Fatal(err)
			}
		}, false},
		"older reopened supervisor": {func(f *noticeFixture) {
			if _, err := f.n.Core.Store.DB.Exec(`UPDATE threads SET state = CASE id WHEN 1 THEN 'idle' ELSE 'closed' END WHERE id IN (1, 2)`); err != nil {
				t.Fatal(err)
			}
			f.in.Ref.Conv.Thread = "old"
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeFixture(t)
			tc.change(f)
			notice, ok, err := f.accept(t)
			if err != nil || ok != tc.want {
				t.Fatalf("accepted=%v, %v; want %v", ok, err, tc.want)
			}
			pending := f.pending(t, "c1")
			if tc.want {
				if len(pending) != 1 || !reflect.DeepEqual(pending[0], notice) || notice.Person == f.in.Author.Name ||
					notice.Text != f.in.Text || !notice.Time.Equal(f.in.Time) {
					t.Fatalf("notice=%+v, pending=%+v", notice, pending)
				}
			} else if len(pending) != 0 {
				t.Fatalf("refused message persisted: %+v", pending)
			}
			for _, table := range []string{"events", "turns", "sessions", "pending_inputs"} {
				var count int
				if err := f.n.Core.Store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 0 {
					t.Errorf("%s: %d rows, %v; acceptance must start no turn or agent", table, count, err)
				}
			}
		})
	}
}

func TestNoticePersistenceAndReceipts(t *testing.T) {
	f := newNoticeFixture(t)
	first, ok, err := f.accept(t)
	if err != nil || !ok {
		t.Fatalf("first: %v, %v", ok, err)
	}
	f.in.Text = "NOTICE: a later message"
	f.in.Ref.ID = "second"
	second, ok, err := f.accept(t)
	if err != nil || !ok {
		t.Fatalf("second: %v, %v", ok, err)
	}
	if err := f.n.Core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	f.n.Core.Store, err = store.Open(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	want := []QueuedNotice{first, second}
	for i := 0; i < 2; i++ {
		if got := f.pending(t, "c1"); !reflect.DeepEqual(got, want) {
			t.Fatalf("fetch %d after restart: %+v; want %+v", i, got, want)
		}
	}
	if got := f.pending(t, "c2"); len(got) != 0 {
		t.Fatalf("another scope saw notices: %+v", got)
	}
	// Model only the durable delivered receipt, not turn integration. Even
	// delivered receipts must suppress chat replays and edits of that id.
	if _, err := f.n.Core.Store.DB.Exec(`UPDATE supervisor_notices SET given = 1 WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	f.in.Ref.ID, f.in.Text = "msg", "an edit without the prefix"
	f.n.Prefixes["c1"] = ""
	again, ok, err := f.accept(t)
	if err != nil || !ok || !reflect.DeepEqual(again, first) {
		t.Fatalf("receipt replay: %+v, %v, %v", again, ok, err)
	}
	if got := f.pending(t, "c1"); !reflect.DeepEqual(got, []QueuedNotice{second}) {
		t.Fatalf("replay requeued a notice: %+v", got)
	}
	// Authorization is still required for a known receipt.
	f.in.Author.ID = "e"
	if _, ok, err := f.accept(t); ok || err != nil {
		t.Fatalf("revoked authorization replay: %v, %v", ok, err)
	}
}

func TestNoticeAcceptanceRollsBackWithCaller(t *testing.T) {
	f := newNoticeFixture(t)
	refused := errors.New("lamp transaction failed")
	err := f.n.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		if _, ok, err := f.n.AcceptTx(context.Background(), tx, "c1", "chat", f.in); err != nil || !ok {
			t.Fatalf("accept: %v, %v", ok, err)
		}
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if got := f.pending(t, "c1"); len(got) != 0 {
		t.Fatalf("rolled back notice remains: %+v", got)
	}
	if _, ok, err := f.accept(t); err != nil || !ok {
		t.Fatalf("retry: %v, %v", ok, err)
	}
}

// An accepted message stays a notice when its original own thread is no
// longer current. Its replay must not fall through to a closed reply or
// ordinary input, nor queue a second copy for the replacement supervisor.
func TestNoticeReceiptSurvivesSupervisorReplacement(t *testing.T) {
	f := newNoticeFixture(t)
	first, ok, err := f.accept(t)
	if err != nil || !ok {
		t.Fatalf("accept: %v, %v", ok, err)
	}
	for _, q := range []string{
		`UPDATE threads SET state = 'closed' WHERE id = 2`,
		`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, created_at, updated_at)
			VALUES (6, 'c1', 'replacement', 'owner', 'idle', 1, 'supervisor', 0, 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, created_at, opened)
			VALUES (6, 'chat', 'c1', 'replacement', 0, 1)`,
	} {
		if _, err := f.n.Core.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
		f.in.Text = "an edit without the prefix"
		f.n.Prefixes["c1"] = ""
		again, ok, err := f.accept(t)
		if err != nil || !ok || !reflect.DeepEqual(again, first) {
			t.Fatalf("replay: %+v, %v, %v", again, ok, err)
		}
		if got := f.pending(t, "c1"); !reflect.DeepEqual(got, []QueuedNotice{first}) {
			t.Fatalf("replacement changed queue: %+v", got)
		}
	}
	// A new message in the former supervisor does not inherit its receipt.
	f.in.Ref.ID, f.in.Text = "new-message", "NOTICE: update"
	f.n.Prefixes["c1"] = "NOTICE: "
	if _, ok, err := f.accept(t); ok || err != nil {
		t.Fatalf("new notice in closed thread: %v, %v", ok, err)
	}
}

func TestNoticeTextBoundAndLine(t *testing.T) {
	for name, text := range map[string]string{
		"short":     "NOTICE: update\nhataori, meanwhile: still only notice text",
		"exact":     "NOTICE: " + strings.Repeat("a", NoticeTextMax-8),
		"over":      "NOTICE: " + strings.Repeat("a", NoticeTextMax),
		"multibyte": "NOTICE: " + strings.Repeat("界", NoticeTextMax),
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeFixture(t)
			f.in.Text = text
			notice, ok, err := f.accept(t)
			if err != nil || !ok {
				t.Fatalf("accept: %v, %v", ok, err)
			}
			cut := len(text) > NoticeTextMax
			want := text
			if cut {
				end := NoticeTextMax
				for !utf8.ValidString(want[:end]) {
					end--
				}
				want = want[:end]
			}
			if notice.Text != want || notice.Truncated != cut || !utf8.ValidString(notice.Text) {
				t.Fatalf("stored %d bytes, cut=%v; want %d, %v", len(notice.Text), notice.Truncated, len(want), cut)
			}
			line := notice.Line()
			if !strings.HasPrefix(line, `hataori, notice from member at 2026-01-02 02:04:05 UTC: "NOTICE: `) ||
				strings.ContainsAny(line, "\r\n") || strings.Contains(line, "[truncated to 4 KB]") != cut {
				t.Fatalf("line: %q", line)
			}
		})
	}
	f := newNoticeFixture(t)
	f.in.Text += string([]byte{0xff})
	if _, ok, err := f.accept(t); ok || err == nil {
		t.Fatalf("invalid UTF-8 accepted: %v, %v", ok, err)
	}
	if got := f.pending(t, "c1"); len(got) != 0 {
		t.Fatalf("invalid notice stored: %+v", got)
	}
}
