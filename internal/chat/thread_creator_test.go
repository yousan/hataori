package chat

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// somebodyElsesThread models a service returning a thread a person opened
// on the trigger before the daemon caught up with that message.
type somebodyElsesThread struct {
	*fake.Driver
	conv surface.Conversation
}

func (d *somebodyElsesThread) OpenThread(context.Context, surface.Conversation, string) (surface.Conversation, bool, error) {
	return d.conv, false, nil
}

func TestTriggerInSomebodyElsesThreadExcludesEarlierInput(t *testing.T) {
	f := newFront(t, workspaces{})
	conv := surface.Conversation{Channel: channel, Thread: "already-there"}
	f.fe.Driver = &somebodyElsesThread{Driver: f.driver, conv: conv}
	old := f.driver.Inject(conv, fake.Person(owner), "old conversation")
	old.Time = time.Now().Add(-time.Hour)
	trigger := f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git new work")
	var opened bool
	var since int64
	if err := f.core.Store.DB.QueryRow(`SELECT opened, since FROM links WHERE thread = ?`, conv.Thread).Scan(&opened, &since); err != nil {
		t.Fatal(err)
	}
	if opened || since != trigger.Time.UnixMilli() {
		t.Errorf("existing thread: opened %v, since %d; want false and the trigger's time %d", opened, since, trigger.Time.UnixMilli())
	}
	if err := f.core.Machine.Apply(context.Background(), 1, session.Input{Kind: session.AgentEvent,
		Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
		t.Fatal(err)
	}
	api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
	if err := api.Send(context.Background(), f.threadAt(t, conv), "ready", control.Input{Text: "ready"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if before, err := f.fe.handleCaughtUp(context.Background(), old); err != nil || !before {
		t.Errorf("earlier input: skipped %v, error %v", before, err)
	}
	// The gateway may have queued this message behind the trigger while
	// NewThread was awaiting its service reply. Live delivery must enforce
	// the same boundary when it finally reaches the linked thread.
	f.fe.Message(old)
	var inputs int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind = 'input' AND json_extract(data, '$.text') = ?`, old.Text).Scan(&inputs); err != nil {
		t.Fatal(err)
	}
	if inputs != 0 {
		t.Errorf("%d earlier messages became input", inputs)
	}
	threads, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}).Threads(context.Background(), control.Filter{})
	if err != nil || len(threads) != 1 || len(threads[0].Links) != 1 || threads[0].Links[0].Opened {
		t.Errorf("reported links: %+v, %v", threads, err)
	}
	f.fe.ArchiveWhenAsleep = map[string]bool{channel: true}
	for _, change := range []string{`{"from":"idle","to":"asleep"}`, `{"from":"idle","to":"closed"}`} {
		rows, err := f.fe.archiveRows(context.Background(), control.Event{Thread: f.threadAt(t, conv), Scope: channel, Kind: "state", Data: []byte(change)}, []surface.Conversation{conv})
		if err != nil || len(rows) != 0 {
			t.Errorf("existing thread lifecycle rows: %v, %v", rows, err)
		}
	}
	next := f.driver.Inject(conv, fake.Person(owner), "new conversation")
	next.Time = time.Now().Add(time.Second)
	f.fe.Message(next)
	if before, err := f.fe.handleCaughtUp(context.Background(), next); before || err != nil {
		t.Errorf("new input: skipped %v, error %v", before, err)
	}
	if got := f.runner.handed(); len(got) != 2 || got[1] != "deliver new conversation" {
		t.Errorf("delivered %v; want ready and new conversation only", got)
	}
}

func TestLiveCallInUnlinkedThreadStillStartsConversation(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "unlinked"}
	f.fe.Message(callMessage(conv, "live-call", fake.Person(owner), "hello"))
	if launches := f.runner.all(); len(launches) != 1 || launches[0].Input.Text != "hello" {
		t.Fatalf("unlinked live call launches: %+v", launches)
	}
}

func TestLiveMessageCannotAcquireALinkMadeDuringHandling(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	conv := surface.Conversation{Channel: channel, Thread: "linked-between-lookups"}
	in := f.driver.Inject(conv, fake.Person(owner), "before the link")
	in.Time = time.Now().Add(-time.Hour)
	as := f.fe.API
	var once sync.Once
	f.fe.API = func(c control.Caller) control.API {
		// receive has already found no link. followUp next resolves its
		// caller and link, while the trigger's catch-up commits the link.
		once.Do(func() {
			if _, err := f.core.Store.DB.Exec(`INSERT INTO links (thread_id, client, channel, thread, made_by, created_at, since, opened)
				VALUES (?, 'chat', ?, ?, 'owner', ?, ?, 0)`, int64(id), channel, conv.Thread, time.Now().UnixMilli(), time.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
		})
		return as(c)
	}
	before := len(f.runner.handed())
	f.fe.Message(in)
	if got := f.runner.handed(); len(got) != before {
		t.Fatalf("delivered %v after link appeared; want no earlier input", got)
	}
	if f.fe.inboundState().isBehind(conv) {
		t.Fatal("the old message failed instead of being skipped")
	}
}

func TestLiveCallCannotAcquireConversationLinkMadeDuringHandling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		at      time.Time
		deliver bool
	}{
		{"earlier", time.Now().Add(-time.Hour), false},
		{"unknown time", time.Time{}, false},
		{"later", time.Now().Add(time.Hour), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := conversationsFront(t)
			ctx := context.Background()
			public := surface.Conversation{Channel: channel, Thread: "original"}
			if err := f.fe.handle(callMessage(public, "original-call", fake.Person(owner), "hello")); err != nil {
				t.Fatal(err)
			}
			launch := f.runner.all()[0]
			if err := f.core.Machine.Apply(ctx, launch.Session, session.Input{Kind: session.AgentEvent,
				Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
				t.Fatal(err)
			}
			if err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend}).Send(ctx, launch.Thread, "ready", control.Input{Text: "ready"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			conv := surface.Conversation{Channel: channel, Thread: "conversation-linked-late"}
			in := callMessage(conv, "old-call", fake.Person(owner), "queued call")
			in.Time = tc.at
			converse := f.fe.Converse
			f.fe.Converse = func(ctx context.Context, scope, thread, key, from, text string, at time.Time) (control.ThreadID, error) {
				// Both frontend lookups have already found no link. The parent
				// trigger commits one before Converse resolves the call's target.
				if _, err := f.core.Store.DB.Exec(`INSERT INTO links (thread_id, client, channel, thread, made_by, created_at, since, opened)
			VALUES (?, 'chat', ?, ?, 'owner', ?, ?, 0)`, int64(launch.Thread), channel, conv.Thread, time.Now().UnixMilli(), time.Now().UnixMilli()); err != nil {
					t.Fatal(err)
				}
				return converse(ctx, scope, thread, key, from, text, at)
			}
			before := len(f.runner.handed())
			f.fe.Message(in)
			want := before
			if tc.deliver {
				want++
			}
			if got := f.runner.handed(); len(got) != want {
				t.Fatalf("delivered %v through late conversation link; want %d inputs", got, want)
			}
			if f.fe.inboundState().isBehind(conv) {
				t.Fatal("queued call failed instead of respecting its boundary")
			}
		})
	}
}

// A cached result must retain its creator decision after the front end is
// replaced, before the core has committed the first link.
func TestTriggerCacheKeepsThreadCreator(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "somebody else", true: "client"}[own], func(t *testing.T) {
			f := newFront(t, workspaces{})
			if !own {
				f.fe.Driver = &somebodyElsesThread{Driver: f.driver, conv: surface.Conversation{Channel: channel, Thread: "existing"}}
			}
			in := f.driver.Inject(chanConv, fake.Person(owner), "!go work")
			ctx := context.Background()
			if _, _, err := f.fe.remember(ctx, in.Ref, in.Text); err != nil {
				t.Fatal(err)
			}
			link, opened, err := f.fe.NewThread(ctx, channel, in.Ref.ID, "work")
			if err != nil || opened != own {
				t.Fatalf("first: %v, %v", opened, err)
			}
			// No driver: a persisted result answers without another service call.
			restarted := &FrontEnd{Name: f.fe.Name, Outbox: f.fe.Outbox}
			again, opened, err := restarted.NewThread(ctx, channel, in.Ref.ID, "work")
			if err != nil || again != link || opened != own {
				t.Fatalf("cached: %v, %v, %v; want %v, %v", again, opened, err, link, own)
			}
		})
	}
}

// Returning an existing thread from NewThread must take the same privacy
// check as naming that thread in the request, for both Start and Link.
func TestReturnedExistingThreadKeepsConfinedPrivacyCheck(t *testing.T) {
	for _, link := range []bool{false, true} {
		t.Run(map[bool]string{false: "Start", true: "Link"}[link], func(t *testing.T) {
			f := conversationsFront(t)
			ctx := context.Background()
			private := surface.Conversation{Channel: channel, Thread: "private"}
			f.driver.SetPrivate(private, true)
			var id control.ThreadID
			if link {
				if err := f.fe.handle(callMessage(surface.Conversation{Channel: channel, Thread: "public"}, "public", fake.Person(owner), "hello")); err != nil {
					t.Fatal(err)
				}
				id = f.runner.all()[0].Thread
				// Remove the existing link so Link asks the owner for one.
				if _, err := f.core.Store.DB.Exec(`DELETE FROM links WHERE thread_id = ?`, int64(id)); err != nil {
					t.Fatal(err)
				}
			}
			f.fe.Driver = &somebodyElsesThread{Driver: f.driver, conv: private}
			var err error
			if link {
				_, err = f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend}).Link(ctx, id, control.LinkRef{Client: "chat", Channel: channel})
			} else {
				err = f.fe.handle(callMessage(chanConv, "private-result", fake.Person(owner), "hello"))
			}
			if link && !errors.Is(err, control.ErrForbidden) || !link && err != nil {
				t.Fatalf("private returned thread: %v; want forbidden", err)
			}
			var n int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM links WHERE thread = ?`, private.Thread).Scan(&n); err != nil || n != 0 {
				t.Fatalf("private links %d, error %v", n, err)
			}
			if !link && len(f.runner.all()) != 0 {
				t.Fatal("private session launched")
			}
		})
	}
}
