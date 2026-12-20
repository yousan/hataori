package chat

import (
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// postThreadStore opens a store with worker thread 7 and supervisor
// conversation 8 of scope c1. Thread 7 is linked in ta by client f, and
// conversation 8 in tb by f and in ta by g.
func postThreadStore(t *testing.T) *store.Store {
	t.Helper()
	st := openStore(t, t.TempDir())
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, kind, created_at, updated_at) VALUES (7, 'c1', 'w', 'x', 'idle', 'ordinary', 0, 0)`,
		`INSERT INTO threads (id, scope, key, started_by, state, kind, created_at, updated_at) VALUES (8, 'c1', 's', 'x', 'idle', 'conversation', 0, 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, made_by, created_at) VALUES (7, 'f', 'c', 'a', 'x', 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, made_by, created_at) VALUES (8, 'f', 'c', 'b', 'x', 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, made_by, created_at) VALUES (8, 'g', 'c', 'a', 'x', 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// appendEvent appends an event of thread (none when 0) and returns its
// position.
func appendEvent(t *testing.T, st *store.Store, thread control.ThreadID) uint64 {
	t.Helper()
	var pos uint64
	err := st.Update(ctx, func(tx *store.Tx) error {
		var err error
		scope := ""
		if thread == 0 {
			scope = "c1"
		}
		pos, err = tx.Append(ctx, control.Event{Thread: thread, Scope: scope, Kind: "text", Data: []byte(`{"session":1,"text":"t","final":true}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pos
}

// send writes r to o, waits until its sender has posted it and returns
// the message it posted.
func send(t *testing.T, o *Outbox, r Row) surface.MessageRef {
	t.Helper()
	if err := o.Write(ctx, r); err != nil {
		t.Fatal(err)
	}
	var ref surface.MessageRef
	waitFor(t, "the row sent", func() bool {
		got, ok, err := o.Sent(ctx, r.Event, r.Part)
		if err != nil {
			t.Fatal(err)
		}
		ref = got
		return ok
	})
	return ref
}

func wantPostThread(t *testing.T, o *Outbox, ref surface.MessageRef, want control.ThreadID, wantOK bool) {
	t.Helper()
	got, ok, err := o.PostThread(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || ok != wantOK {
		t.Fatalf("PostThread(%+v) = %d, %v; want %d, %v", ref, got, ok, want, wantOK)
	}
}

// A post that the sender posted is found as its thread's: a worker
// thread's, and a supervisor conversation's in its linked chat thread.
// Another part of the same event posted as the same message keeps it.
func TestPostThreadOfSentPosts(t *testing.T) {
	st := postThreadStore(t)
	o := &Outbox{Store: st, Client: "f", Driver: fake.New()}
	run(t, o)

	worker := send(t, o, row(appendEvent(t, st, 7), 0, ta, "worker"))
	wantPostThread(t, o, worker, 7, true)

	conv := appendEvent(t, st, 8)
	supervisor := send(t, o, row(conv, 0, tb, "supervisor"))
	wantPostThread(t, o, supervisor, 8, true)

	// Two rows of one thread sent as one message still name one thread.
	if _, err := st.DB.Exec(`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, ref, created_at, link)
		VALUES ('f', ?, 1, 'c', 'b', '{}', 'sent', ?, 0, 0)`, appendEvent(t, st, 8), supervisor.ID); err != nil {
		t.Fatal(err)
	}
	wantPostThread(t, o, supervisor, 8, true)
}

// A sent post is found only by the client that posted it, in the channel
// and chat thread it was posted in.
func TestPostThreadIsBoundToClientAndConversation(t *testing.T) {
	st := postThreadStore(t)
	f := &Outbox{Store: st, Client: "f", Driver: fake.New()}
	g := &Outbox{Store: st, Client: "g", Driver: fake.New()}
	run(t, g)

	// g posts conversation 8's event in ta, where f shows thread 7.
	posted := send(t, g, row(appendEvent(t, st, 8), 0, ta, "g's post"))
	wantPostThread(t, g, posted, 8, true)
	wantPostThread(t, f, posted, 0, false)

	for _, other := range []surface.Conversation{
		{Channel: "c2", Thread: ta.Thread}, // another channel
		{Channel: ta.Channel, Thread: "z"}, // another chat thread
	} {
		wantPostThread(t, g, surface.MessageRef{Conv: other, ID: posted.ID}, 0, false)
	}
}

// Without a sent post row of a thread's event, a message is not known as
// an own post.
func TestPostThreadUnknown(t *testing.T) {
	st := postThreadStore(t)
	d := fake.New()
	o := &Outbox{Store: st, Client: "f", Driver: d}
	run(t, o)

	// An empty ID, also where a row of a thread was sent with no ref.
	wantPostThread(t, o, surface.MessageRef{Conv: ta}, 0, false)
	if _, err := st.DB.Exec(`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, ref, created_at, link)
		VALUES ('f', ?, 0, 'c', 'a', '{}', 'sent', '', 0, 1)`, appendEvent(t, st, 7)); err != nil {
		t.Fatal(err)
	}
	wantPostThread(t, o, surface.MessageRef{Conv: ta}, 0, false)

	// No row at all.
	wantPostThread(t, o, surface.MessageRef{Conv: ta, ID: "nothing"}, 0, false)

	// A row with each state but sent.
	for _, state := range []string{"pending", "failed", "dropped", "cancelled"} {
		ev := appendEvent(t, st, 7)
		if _, err := st.DB.Exec(`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, ref, created_at, link)
			VALUES ('f', ?, 0, 'c', 'a', '{}', ?, ?, 0, 1)`, ev, state, "m-"+state); err != nil {
			t.Fatal(err)
		}
		wantPostThread(t, o, surface.MessageRef{Conv: ta, ID: "m-" + state}, 0, false)
	}

	// A post of an event of no thread.
	none := send(t, o, row(appendEvent(t, st, 0), 0, ta, "no thread"))
	wantPostThread(t, o, none, 0, false)

	// A lamp on someone else's message records that message, which is no
	// post of hataori's.
	in := d.Inject(ta, surface.Author{ID: "u"}, "hello")
	send(t, o, Row{Event: appendEvent(t, st, 7), Conv: ta, Op: Lamp, On: &in.Ref, Status: surface.Status(1)})
	wantPostThread(t, o, in.Ref, 0, false)
}

// Rows sent as one message that show events of different threads, or of a
// thread and of none, name no thread.
func TestPostThreadOfDifferentThreads(t *testing.T) {
	for _, second := range []control.ThreadID{8, 0} {
		st := postThreadStore(t)
		o := &Outbox{Store: st, Client: "f", Driver: fake.New()}
		run(t, o)
		posted := send(t, o, row(appendEvent(t, st, 7), 0, ta, "first"))
		wantPostThread(t, o, posted, 7, true)
		if _, err := st.DB.Exec(`INSERT INTO chat_outbox (client, event, part, channel, thread, message, state, ref, created_at, link)
			VALUES ('f', ?, 0, 'c', 'a', '{}', 'sent', ?, 0, 99)`, appendEvent(t, st, second), posted.ID); err != nil {
			t.Fatal(err)
		}
		wantPostThread(t, o, posted, 0, false)
	}
}
