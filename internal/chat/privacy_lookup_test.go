package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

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
