package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A refused press of the Reopen button across a restart of the front end
// (#2874; design, sections 5.1, 5.2 and 6.2). The refusal is answered once
// under a key kept in the store, so the same press delivered again by a
// new process, after the scope's language changed, changes nothing; a new
// press is answered in the language its thread's scope has now.

// The scopes of these tests: one whose language changes over the restart,
// one with its own language that does not change, and one with none.
const (
	changedScope = channel // Japanese before the restart, English after
	ownScope     = "c2"    // Japanese in every life
	noneScope    = "c3"    // no language in any life: English
)

const (
	lookupRefusedEN  = "Not reopened: it answered its one question: a look-up's thread is never reopened"
	lookupRefusedJA  = "開き直しませんでした: 一つだけの質問に答え終えています。調べもののスレッドは開き直しません"
	unknownRefusedEN = "Not reopened: the reason is not one this version can show"
	unknownRefusedJA = "開き直しませんでした: この版では表示できない理由です"
)

// futureRefusal is the core of another version: it refuses every reopen
// with a code this front end does not know. It is an adversarial stand-in,
// not captured output.
type futureRefusal struct{ control.API }

func (futureRefusal) ReopenThread(context.Context, control.ThreadID) (control.Reopened, error) {
	return control.Reopened{}, &control.ReopenRefused{Reason: "a reason of a newer core", Code: "a_code_from_a_newer_core"}
}

// life is one run of the process: a front end, its core, its outbox and its
// event reader over the store at a root. end stops them and closes the
// store, as a stopped process leaves it.
type life struct {
	*front
	future *atomic.Bool // the core refuses as futureRefusal while set
	end    func()
}

// languages is each test scope's language in one life.
func languages(changed, own, none string) map[string]Scope {
	return map[string]Scope{changedScope: {Enabled: true, Language: changed}, ownScope: {Enabled: true, Language: own},
		noneScope: {Enabled: true, Language: none}}
}

// restartedLife starts a life over the store at root that posts to d, the
// service, which outlives every life. p is the people as this life's
// configuration names them.
func restartedLife(t *testing.T, root string, d *flaky, p *people.Directory, scopes map[string]Scope) life {
	t.Helper()
	st := openStore(t, root)
	lb := &logBuf{}
	lg := slog.New(slog.NewTextHandler(lb, nil))
	r := &starts{}
	fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: p, Log: lg,
		Outbox: &Outbox{Store: st, Client: "chat", Driver: d, People: p, Log: lg, Retry: 5 * time.Millisecond},
		Scopes: scopes}
	cs := map[string]core.Scope{}
	for name := range scopes {
		cs[name] = core.Scope{Enabled: true, Owner: "chat"}
	}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: r, Workspaces: workspaces{},
		People: p, Scopes: cs, Owners: map[string]control.ScopeOwner{"chat": fe}}
	future := &atomic.Bool{}
	fe.API = func(caller control.Caller) control.API {
		if future.Load() {
			return futureRefusal{c.As(caller)}
		}
		return c.As(caller)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { fe.Outbox.Run(ctx); close(done) }()
	f := &front{fe: fe, driver: d.Driver, runner: r, log: lb, core: c}
	stopShowing := f.showing(t)
	var once sync.Once
	end := func() {
		once.Do(func() {
			fe.bg.Wait()
			stopShowing()
			cancel()
			<-done
			if err := st.Close(); err != nil {
				t.Errorf("closing the store: %v", err)
			}
		})
	}
	t.Cleanup(end)
	return life{front: f, future: future, end: end}
}

// settle waits until this life has done all it will do with what it was
// given: every press handled, every event read and every row sent. Each is
// read from the store, not guessed from time.
func (l life) settle(t *testing.T) {
	t.Helper()
	l.fe.bg.Wait()
	db := l.fe.Outbox.Store.DB
	waitFor(t, "the reader at the last event", func() bool {
		var last, cursor uint64
		if err := db.QueryRow(`SELECT coalesce(max(pos), 0) FROM events`).Scan(&last); err != nil {
			return false
		}
		if last == 0 {
			return true
		}
		return db.QueryRow(`SELECT pos FROM chat_cursors WHERE client = 'chat'`).Scan(&cursor) == nil && cursor >= last
	})
	waitFor(t, "no row waiting in the outbox", func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM chat_outbox WHERE client = 'chat' AND state = 'pending'`).Scan(&n) == nil && n == 0
	})
}

// dump is every row of query, one line each.
func (l life) dump(t *testing.T, query string) string {
	t.Helper()
	rows, err := l.fe.Outbox.Store.DB.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, v := range vals {
			if s, ok := v.([]byte); ok {
				v = string(s)
			}
			fmt.Fprintf(&b, "%s=%v ", cols[i], v)
		}
		b.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// persisted is what the store holds of the threads, their sessions and
// events, the held messages and the answers: what a press could change.
func (l life) persisted(t *testing.T) string {
	t.Helper()
	return strings.Join([]string{
		l.dump(t, `SELECT id, scope, state, kind, workspace FROM threads ORDER BY id`),
		l.dump(t, `SELECT id, thread_id, state FROM sessions ORDER BY id`),
		l.dump(t, `SELECT count(*), coalesce(max(pos), 0) FROM events`),
		l.dump(t, `SELECT channel, message, thread_id, conv_thread, author, text FROM chat_reopen_held ORDER BY channel, message`),
		l.dump(t, `SELECT channel, message FROM chat_notices ORDER BY channel, message`),
		l.dump(t, `SELECT event, part, channel, thread, message, state, ref FROM chat_outbox ORDER BY id`),
	}, "--\n")
}

// noticesIn is the text of every notice sent in conv, as the outbox keeps
// it, oldest first.
func (l life) noticesIn(t *testing.T, conv surface.Conversation) []string {
	t.Helper()
	rows, err := l.fe.Outbox.Store.DB.Query(`SELECT message FROM chat_outbox WHERE client = 'chat' AND event = 0
		AND channel = ? AND thread = ? AND state = 'sent' ORDER BY id`, conv.Channel, conv.Thread)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var encoded string
		if err := rows.Scan(&encoded); err != nil {
			t.Fatal(err)
		}
		var m surface.Message
		if err := json.Unmarshal([]byte(encoded), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m.Text)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// heldPress has the owner write in the closed thread th and returns the
// press of the Reopen button of the reply, with its message held.
func (l life) heldPress(t *testing.T, th surface.Conversation) surface.Selection {
	t.Helper()
	in := l.deliver(th, fake.Person(owner), "are you there")
	reply := l.closedReplyIn(t, th, in)
	if len(reply.Message.Choices) != 1 || !strings.HasPrefix(reply.Message.Choices[0].Token, reopenToken) {
		t.Fatalf("the closed reply has %+v, want the Reopen button", reply.Message.Choices)
	}
	l.settle(t)
	return surface.Selection{Ref: reply.Ref, Author: fake.Person(owner), Token: reply.Message.Choices[0].Token}
}

// press delivers s and returns what it added: the notices the outbox sent
// and the posts the service saw in the conversation of the press.
func (l life) press(t *testing.T, d *flaky, s surface.Selection) (notices, posts []string) {
	t.Helper()
	conv := s.Ref.Conv
	n, p := len(l.noticesIn(t, conv)), len(postsIn(d.Driver, conv))
	l.fe.Choice(s)
	l.settle(t)
	return l.noticesIn(t, conv)[n:], postsIn(d.Driver, conv)[p:]
}

// noChange delivers s and fails unless the store and the service are as
// they were: nothing reopened, sent, held or answered.
func (l life) noChange(t *testing.T, d *flaky, what string, s surface.Selection) {
	t.Helper()
	before, tries := l.persisted(t), d.allTries()
	l.fe.Choice(s)
	l.settle(t)
	if after := l.persisted(t); after != before {
		t.Fatalf("%s changed the store:\nbefore\n%s\nafter\n%s", what, before, after)
	}
	if now := d.allTries(); now != tries {
		t.Fatalf("%s posted %d more times", what, now-tries)
	}
}

// allTries is how many posts the service was asked for, in any
// conversation.
func (f *flaky) allTries() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, keys := range f.attempts {
		n += len(keys)
	}
	return n
}

// revokedPeople are the people as a configuration names them after the
// owner's ownership was taken away: the same people, with someone else,
// who presses nothing here, as the owner.
func revokedPeople() *people.Directory {
	return people.New([]people.Person{{Name: "owner", IDs: []string{"chat:" + owner}}, {Name: "hook", IDs: []string{"chat:" + hook}},
		{Name: "grace", IDs: []string{"chat:" + outsider}}, {Name: "heir", IDs: []string{"chat:heir-1"}}},
		"heir", map[string][]string{channel: {"hook"}})
}

// closedLookups starts a look-up in each test scope and closes it: the core
// refuses to reopen each, with code lookup.
func (l life) closedLookups(t *testing.T) map[string]surface.Conversation {
	t.Helper()
	in := map[string]surface.Conversation{}
	for _, scope := range []string{changedScope, ownScope, noneScope} {
		id, th := l.closedIn(t, surface.Conversation{Channel: scope})
		l.setKind(t, id, control.KindLookup)
		in[scope] = th
	}
	l.settle(t)
	return in
}

// The refused press, delivered again after two restarts, the scope's
// language changed and the owner's ownership taken away and given back,
// reopens nothing and is not answered again; a new press is answered in
// the language its thread's scope has now; and no press of anyone else,
// of a revoked owner or bound to another conversation, reopens a thread
// whose message is held.
func TestReopenRefusalStaysAnsweredAcrossARestart(t *testing.T) {
	root := t.TempDir()
	d := newFlaky() // the service, the same in every life
	threadState := func(l life, conv surface.Conversation) string {
		return l.dump(t, fmt.Sprintf(`SELECT state, workspace FROM threads WHERE id = %d`, int64(l.threadOf(t, conv))))
	}

	// First life: Japanese in the scope that changes, as in the other.
	first := restartedLife(t, root, d, testPeople(), languages("ja", "ja", ""))
	lookups := first.closedLookups(t)
	// An ordinary closed thread: a press of its owner reopens it. Its
	// held message's button is pressed in no life before the last.
	_, ordinary := first.closedIn(t, chanConv)
	first.settle(t)
	retained := first.heldPress(t, ordinary)
	refused := first.heldPress(t, lookups[changedScope])
	refusedState := threadState(first, lookups[changedScope])
	notices, posts := first.press(t, d, refused)
	if len(notices) != 1 || notices[0] != lookupRefusedJA || len(posts) != 1 || posts[0] != lookupRefusedJA {
		t.Fatalf("the first press: notices %q, posts %q, want once %q", notices, posts, lookupRefusedJA)
	}
	first.noChange(t, d, "the same press again in the same life", refused)
	first.end()

	// Second life: the owner's ownership is taken away and the scope's
	// language is English. The retained buttons give a revoked owner no
	// authority, and the refusal is not answered again.
	second := restartedLife(t, root, d, revokedPeople(), languages("en", "ja", ""))
	second.settle(t)
	second.noChange(t, d, "the revoked owner's press of the retained button", retained)
	second.noChange(t, d, "the revoked owner's press of the refused button", refused)
	second.end()

	// Third life: the owner is the owner again.
	third := restartedLife(t, root, d, testPeople(), languages("en", "ja", ""))
	third.settle(t)
	if got := threadState(third, lookups[changedScope]); got != refusedState {
		t.Fatalf("the refused thread after the restarts: %s, want %s", got, refusedState)
	}
	third.noChange(t, d, "the exact refused press after the restarts", refused)
	third.noChange(t, d, "the exact refused press delivered twice", refused)

	notOwner := retained
	notOwner.Author = fake.Person(outsider)
	third.noChange(t, d, "someone else's press of the retained button", notOwner)
	rebound := retained
	rebound.Ref.Conv = lookups[changedScope]
	third.noChange(t, d, "the retained button pressed in another conversation", rebound)

	// A new press is answered in its scope's language now: the changed
	// scope's new English; the other scope's own Japanese, which differs
	// from it; English where none is set.
	for _, tc := range []struct {
		scope  string
		future bool
		want   string
	}{
		{changedScope, false, lookupRefusedEN},
		{ownScope, false, lookupRefusedJA},
		{noneScope, false, lookupRefusedEN},
		{ownScope, true, unknownRefusedJA},
		{noneScope, true, unknownRefusedEN},
	} {
		s := third.heldPress(t, lookups[tc.scope])
		third.future.Store(tc.future)
		notices, posts := third.press(t, d, s)
		if len(notices) != 1 || notices[0] != tc.want || len(posts) != 1 || posts[0] != tc.want {
			t.Fatalf("a new press in %s (unknown code %v): notices %q, posts %q, want once %q",
				tc.scope, tc.future, notices, posts, tc.want)
		}
		// Again, refused for the same reason: answered once.
		third.noChange(t, d, "the new press again", s)
		third.future.Store(false)
	}
	if got := threadState(third, lookups[changedScope]); got != refusedState {
		t.Fatalf("the refused thread after the new presses: %s, want %s", got, refusedState)
	}

	// The retained button was a real one: its owner's press reopens its
	// thread, so the presses above were refused for who pressed, not for
	// what the thread was.
	third.fe.Choice(retained)
	third.settle(t)
	var state string
	if err := third.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM threads WHERE id = ?`,
		int64(third.threadOf(t, ordinary))).Scan(&state); err != nil || state == string(control.Closed) {
		t.Fatalf("the owner's press of the retained button left the thread %q, %v; want it reopened", state, err)
	}
}

// The control of the test above: with the kept answer to the press gone,
// its key and its row, the same press after the restart is answered a
// second time, in the new language. So the redelivered press reaches the
// refusal, and in the test above it is the kept answer that keeps it from
// being answered again.
func TestReopenRefusalWithoutItsKeptAnswerIsAnsweredAgain(t *testing.T) {
	root := t.TempDir()
	d := newFlaky()
	first := restartedLife(t, root, d, testPeople(), languages("ja", "ja", ""))
	lookups := first.closedLookups(t)
	refused := first.heldPress(t, lookups[changedScope])
	if notices, _ := first.press(t, d, refused); len(notices) != 1 || notices[0] != lookupRefusedJA {
		t.Fatalf("the first press: %q", notices)
	}
	for _, q := range []string{
		`DELETE FROM chat_outbox WHERE event = 0 AND part = -(SELECT rowid FROM chat_notices WHERE message LIKE 'reopen-refused:%')`,
		`DELETE FROM chat_notices WHERE message LIKE 'reopen-refused:%'`,
	} {
		if res, err := first.fe.Outbox.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		} else if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s: %d rows", q, n)
		}
	}
	first.end()

	second := restartedLife(t, root, d, testPeople(), languages("en", "ja", ""))
	second.settle(t)
	notices, posts := second.press(t, d, refused)
	if len(notices) != 1 || notices[0] != lookupRefusedEN || len(posts) != 1 || posts[0] != lookupRefusedEN {
		t.Fatalf("without the kept answer: notices %q, posts %q, want once more %q", notices, posts, lookupRefusedEN)
	}
}
