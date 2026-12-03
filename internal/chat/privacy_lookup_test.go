package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type failingPrivacyDriver struct {
	*fake.Driver
	err error
}

func (d *failingPrivacyDriver) PrivateThread(ctx context.Context, conv surface.Conversation) (bool, error) {
	if d.err != nil {
		err := d.err
		d.err = nil
		return true, err
	}
	return d.Driver.PrivateThread(ctx, conv)
}

func assertPrivacyLookupFailure(t *testing.T, f *front, err error, diagnostic string) {
	t.Helper()
	if err == nil || errors.Is(err, control.ErrForbidden) {
		t.Error("lookup failure must remain an error distinct from confirmed-private refusal")
	}
	log := strings.Join(f.log.lines(), "\n")
	if !strings.Contains(log, "thread privacy lookup failed") || !strings.Contains(log, diagnostic) {
		t.Errorf("lookup failure diagnostic missing from log: %s", log)
	}
	var notices int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE message LIKE ?`, "%"+PrivateConversationLine+"%").Scan(&notices); err != nil {
		t.Fatal(err)
	}
	if notices != 0 || strings.Contains(log, PrivateConversationLine) {
		t.Error("failed lookup was described as a private thread")
	}
}

func TestPrivacyLookupFailureRetriesCall(t *testing.T) {
	for _, lookupErr := range []error{errors.New("503 service unavailable"), context.DeadlineExceeded, control.ErrForbidden} {
		t.Run(lookupErr.Error(), func(t *testing.T) {
			f := conversationsFront(t)
			f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: lookupErr}
			conv := surface.Conversation{Channel: channel, Thread: "public"}
			in := callMessage(conv, "retry-same-call", fake.Person(owner), "hello")
			assertPrivacyLookupFailure(t, f, f.fe.handle(in), lookupErr.Error())
			if len(f.runner.all()) != 0 {
				t.Fatal("failed lookup started a conversation")
			}
			var links int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM links`).Scan(&links); err != nil {
				t.Fatal(err)
			}
			if links != 0 {
				t.Fatal("failed lookup accepted a link")
			}
			if err := f.fe.handle(in); err != nil {
				t.Fatal(err)
			}
			if got := f.runner.all(); len(got) != 1 || got[0].Input.Text != "hello" {
				t.Fatalf("same call did not start exactly once after recovery: %+v", got)
			}
		})
	}
}

func TestPrivacyLookupFailureRefusesLink(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
		t.Fatal(err)
	}
	f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: errors.New("503 service unavailable")}
	l := control.LinkRef{Client: "chat", Channel: channel, Thread: "unchecked"}
	_, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead | control.OpSend}).Link(context.Background(), f.runner.all()[0].Thread, l)
	assertPrivacyLookupFailure(t, f, err, "503 service unavailable")
	var links int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM links WHERE client = ? AND channel = ? AND thread = ?`, l.Client, l.Channel, l.Thread).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 0 {
		t.Fatal("failed lookup accepted a link")
	}
}

func TestPrivacyLookupFailureRetriesFollowUp(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
		t.Fatal(err)
	}
	l := f.runner.all()[0]
	if err := f.core.Machine.Apply(context.Background(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
		t.Fatal(err)
	}
	f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: context.DeadlineExceeded}
	in := callMessage(conv, "follow-up", fake.Person(owner), "next")
	assertPrivacyLookupFailure(t, f, f.fe.handle(in), context.DeadlineExceeded.Error())
	if len(f.runner.handed()) != 0 {
		t.Fatal("failed lookup delivered input")
	}
	if err := f.fe.handle(in); err != nil {
		t.Fatal(err)
	}
	if got := f.runner.handed(); len(got) != 1 || got[0] != "deliver next" {
		t.Fatalf("same follow-up did not deliver after recovery: %v", got)
	}
}

func TestPrivacyLookupFailureScrubsCredentials(t *testing.T) {
	for _, scheme := range []string{"Bearer", "Bot", "Basic"} {
		t.Run(scheme, func(t *testing.T) {
			f := conversationsFront(t)
			const secret = "synthetic-private-credential"
			f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: errors.New("503 service unavailable GET https://example.invalid/" + secret + "?auth=" + secret + " Authorization: " + scheme + " " + secret)}
			err := f.fe.CheckLink(context.Background(), control.LinkRef{Client: "chat", Channel: channel, Thread: "public"}, control.KindConversation)
			assertPrivacyLookupFailure(t, f, err, "503 service unavailable")
			if strings.Contains(strings.Join(f.log.lines(), "\n"), secret) || (err != nil && strings.Contains(err.Error(), secret)) {
				t.Fatal("lookup failure exposed a credential")
			}
		})
	}
}

func TestPrivacyLookupFailureRetriesUnlinkedCallThroughCatchUp(t *testing.T) {
	for _, private := range []bool{false, true} {
		t.Run(map[bool]string{false: "public after restart", true: "confirmed private"}[private], func(t *testing.T) {
			f := conversationsFront(t)
			conv := surface.Conversation{Channel: channel, Thread: "public"}
			inject := func(conv surface.Conversation, text string) surface.Inbound {
				return f.driver.InjectWith(conv, fake.Person(owner), "<@self> "+text, func(in *surface.Inbound) {
					in.Call = true
					in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
				})
			}
			inject(conv, "old unhandled mention")
			in := inject(conv, "retry this live call")
			f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: errors.New("503 service unavailable")}
			f.fe.receive(in)
			if !f.fe.inboundState().isBehind(conv) || len(f.runner.all()) != 0 || f.storedCursor(conv) == in.Cursor {
				t.Fatal("failed live call was not left behind without starting")
			}
			// A second lookup failure must leave the recorded call retryable.
			f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: context.DeadlineExceeded}
			f.fe.catchUp(context.Background(), conv)
			if !f.fe.inboundState().isBehind(conv) || len(f.runner.all()) != 0 {
				t.Fatal("catch-up passed over the failed live call")
			}
			// The same message ID in another unlinked thread is not authorized
			// for replay by this thread's pending record.
			other := surface.Conversation{Channel: channel, Thread: "other"}
			f.driver.InjectWith(other, fake.Person(owner), "<@self> unrelated", func(msg *surface.Inbound) {
				msg.Ref.ID = in.Ref.ID
				msg.Call = true
				msg.OwnMentions = in.OwnMentions
			})
			f.fe.catchUp(context.Background(), other)
			if len(f.runner.all()) != 0 {
				t.Fatal("retry record matched a different thread")
			}
			restartPrivacyFront(f)
			convs, err := f.fe.toCatchUp(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, c := range convs {
				found = found || c == conv
			}
			if !found {
				t.Fatal("restart lost the unlinked conversation needing retry")
			}
			f.driver.SetPrivate(conv, private)
			f.fe.catchUp(context.Background(), conv)
			if f.fe.inboundState().isBehind(conv) || f.storedCursor(conv) != in.Cursor {
				t.Fatal("recovered catch-up did not advance")
			}
			if got := f.runner.all(); private && len(got) != 0 || !private && (len(got) != 1 || got[0].Input.Text != "retry this live call") {
				t.Fatalf("recovery replayed old history or accepted private access: %+v", got)
			}
			var pending int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_call_retries`).Scan(&pending); err != nil || pending != 0 {
				t.Fatalf("handled retry remains recorded: %d, %v", pending, err)
			}
			f.fe.catchUp(context.Background(), conv)
			f.fe.receive(in)
			want := 1
			if private {
				want = 0
			}
			if len(f.runner.all()) != want {
				t.Fatal("redelivery started another conversation")
			}
		})
	}
}

func TestPrivacyLookupRetryIsRetiredWhenConversationIsGone(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "deleted"}
	in := f.driver.InjectWith(conv, fake.Person(owner), "<@self> hello", func(in *surface.Inbound) {
		in.Call = true
		in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
	})
	f.fe.Driver = &failingPrivacyDriver{Driver: f.driver, err: context.DeadlineExceeded}
	f.fe.receive(in)
	f.driver.Fail(fake.OpSince, 1, surface.ErrGone)
	f.fe.catchUp(context.Background(), conv)
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_call_retries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("gone conversation retains retry: %d, %v", n, err)
	}
	if !f.fe.inboundState().isGone(conv) || len(f.runner.all()) != 0 {
		t.Fatal("gone conversation was retried or started")
	}
}

func restartPrivacyFront(f *front) {
	old := f.fe
	f.fe = &FrontEnd{Name: old.Name, Driver: old.Driver, Trigger: old.Trigger, People: old.People, Log: old.Log,
		Outbox: old.Outbox, Scopes: old.Scopes, API: old.API, CheckCall: old.CheckCall, Converse: old.Converse, Retry: old.Retry}
	f.core.Owners[f.fe.Name] = f.fe
}

type privacyRetryDriver struct {
	*failingPrivacyDriver
	omit   string
	cancel context.CancelFunc
}

func (d *privacyRetryDriver) Since(ctx context.Context, conv surface.Conversation, cursor string) ([]surface.Inbound, error) {
	msgs, err := d.Driver.Since(ctx, conv, cursor)
	out := msgs[:0]
	for _, in := range msgs {
		if in.Ref.ID != d.omit {
			out = append(out, in)
		}
	}
	return out, err
}

func (d *privacyRetryDriver) PrivateThread(ctx context.Context, conv surface.Conversation) (bool, error) {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
		return true, ctx.Err()
	}
	return d.failingPrivacyDriver.PrivateThread(ctx, conv)
}

func TestPrivacyLookupRetryKeepsLaterLiveCallWhenFirstDisappears(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	inject := func(text string) surface.Inbound {
		return f.driver.InjectWith(conv, fake.Person(owner), "<@self> "+text, func(in *surface.Inbound) {
			in.Call = true
			in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
		})
	}
	a := inject("first call")
	d := &privacyRetryDriver{failingPrivacyDriver: &failingPrivacyDriver{Driver: f.driver, err: context.DeadlineExceeded}, omit: a.Ref.ID}
	f.fe.Driver = d
	f.fe.receive(a)
	b := f.driver.InjectWith(conv, fake.Person(owner), "<@self> later live call", func(in *surface.Inbound) {
		in.Time = a.Time.Add(time.Millisecond)
		in.Call = true
		in.OwnMentions = a.OwnMentions
	})
	f.fe.receive(b)
	restartPrivacyFront(f)
	f.fe.catchUp(context.Background(), conv)
	if got := f.runner.all(); len(got) != 1 || got[0].Input.Text != "later live call" {
		t.Fatalf("later live call was lost: %+v", got)
	}
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_call_retries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deleted first call retains retry after progress: %d, %v", n, err)
	}
}

func TestPrivacyLookupRetrySurvivesCancellationDuringLookup(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	in := f.driver.InjectWith(conv, fake.Person(owner), "<@self> hello", func(in *surface.Inbound) {
		in.Call = true
		in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.fe.ctx = ctx
	f.fe.Driver = &privacyRetryDriver{failingPrivacyDriver: &failingPrivacyDriver{Driver: f.driver}, cancel: cancel}
	f.fe.receive(in)
	if len(f.runner.all()) != 0 {
		t.Fatal("cancelled lookup accepted access")
	}
	restartPrivacyFront(f)
	f.fe.catchUp(context.Background(), conv)
	if got := f.runner.all(); len(got) != 1 || got[0].Input.Text != "hello" {
		t.Fatalf("shutdown lost live call: %+v", got)
	}
}

func TestPrivacyLookupRetryKeepsCursorBeforeUnseenCall(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	inject := func(text string) surface.Inbound {
		return f.driver.InjectWith(conv, fake.Person(owner), "<@self> "+text, func(in *surface.Inbound) {
			in.Call = true
			in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
		})
	}
	a := inject("first call")
	d := &privacyRetryDriver{failingPrivacyDriver: &failingPrivacyDriver{Driver: f.driver, err: context.DeadlineExceeded}, omit: a.Ref.ID}
	f.fe.Driver = d
	f.fe.receive(a)
	f.fe.catchUp(context.Background(), conv) // temporarily empty history
	if !f.fe.inboundState().isBehind(conv) {
		t.Fatal("unseen live call stopped retrying")
	}
	b := inject("next call")
	f.fe.receive(b)
	if f.storedCursor(conv) == b.Cursor || len(f.runner.all()) != 0 {
		t.Fatal("later live call advanced past an unresolved call")
	}
	d.omit = ""
	f.fe.catchUp(context.Background(), conv)
	if got := f.runner.all(); len(got) != 1 || got[0].Input.Text != "first call" {
		t.Fatalf("first live call was lost: %+v", got)
	}
}

func TestPrivacyLookupRetryBeforeLinkBoundaryIsCleared(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	start := callMessage(conv, "start", fake.Person(owner), "hello")
	if err := f.fe.handle(start); err != nil {
		t.Fatal(err)
	}
	in := f.driver.InjectWith(conv, fake.Person(owner), "<@self> old", func(in *surface.Inbound) {
		in.Call = true
		in.OwnMentions = start.OwnMentions
		in.Time = start.Time.Add(-time.Second)
	})
	f.fe.receive(in)
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_call_retries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("pre-link live call retains retry: %d, %v", n, err)
	}
}

func TestPrivacyLookupRetryRecoversFailedInitialRecord(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	in := f.driver.InjectWith(conv, fake.Person(owner), "<@self> hello", func(in *surface.Inbound) {
		in.Call = true
		in.OwnMentions = []surface.Span{{Start: 0, End: len("<@self>")}}
	})
	if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER reject_retry BEFORE INSERT ON chat_call_retries BEGIN SELECT RAISE(FAIL,'temporary write failure'); END`); err != nil {
		t.Fatal(err)
	}
	f.fe.receive(in)
	if !f.fe.inboundState().isBehind(conv) || len(f.runner.all()) != 0 {
		t.Fatal("failed first write was handled")
	}
	if _, err := f.core.Store.DB.Exec(`DROP TRIGGER reject_retry`); err != nil {
		t.Fatal(err)
	}
	f.fe.catchUp(context.Background(), conv)
	if got := f.runner.all(); len(got) != 1 || got[0].Input.Text != "hello" {
		t.Fatalf("first write failure lost live call: %+v", got)
	}
}

func TestPrivacyLookupRetryCursorAndRetirementAreAtomic(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "public"}
	if _, err := f.core.Store.DB.Exec(`INSERT INTO chat_call_retries(client,channel,thread,message,at) VALUES('chat',?,?,?,1)`, conv.Channel, conv.Thread, "deleted"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER reject_retry_delete BEFORE DELETE ON chat_call_retries BEGIN SELECT RAISE(FAIL,'temporary delete failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.setCaughtUpCursor(context.Background(), conv, "later", 2); err == nil {
		t.Fatal("failed retirement committed")
	}
	if got := f.storedCursor(conv); got == "later" {
		t.Fatal("cursor advanced without retiring older ref")
	}
	if _, err := f.core.Store.DB.Exec(`DROP TRIGGER reject_retry_delete`); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.setCaughtUpCursor(context.Background(), conv, "later", 2); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_call_retries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("retry remains: %d %v", n, err)
	}
}
