package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface/fake"
)

// A dashboard command whose private message fails is delivered again, in
// the same front end and after a front-end restart: it makes no second
// link, posts no second answer and no private message, and leaves no
// delivery receipt behind.
func TestDashboardRedeliveryAfterAFailedPrivateMessage(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Driver = echoing{fe.Driver.(*fake.Driver)} })
	l := &links{}
	f.core.SignIn = l
	c := f.command(chanConv, fake.Person(owner), "failed-dm", dashboardCommand)
	if n := l.made(); n != 1 {
		t.Fatalf("links after the first delivery=%d, want one", n)
	}
	f.fe.Command(c) // redelivered to the same front end
	if n := l.made(); n != 1 {
		t.Fatalf("links after a redelivery=%d, want the first only", n)
	}
	old := f.fe
	f.fe = &FrontEnd{Name: old.Name, Driver: old.Driver, Trigger: old.Trigger, People: old.People, Log: old.Log,
		Outbox: old.Outbox, Scopes: old.Scopes, API: old.API, SignInWay: old.SignInWay}
	f.fe.Command(c) // redelivered after a front-end restart
	if n := l.made(); n != 1 {
		t.Fatalf("links after a restart and redelivery=%d, want the first only", n)
	}

	f.settled(t, chanConv)
	var answers []string
	for _, call := range f.driver.Calls(chanConv) {
		if call.Op != fake.OpPost || statusPost(call) || call.Message.Text == "marker" {
			continue
		}
		if call.Message.ReplyTo == nil || *call.Message.ReplyTo != *c.Reply {
			t.Fatalf("a post that answers no command response: %q", call.Message.Text)
		}
		if !strings.Contains(call.Message.Text, "direct message could not be sent") || strings.Contains(call.Message.Text, testToken) {
			t.Fatalf("answer %q, want the failed direct message, without the link", call.Message.Text)
		}
		answers = append(answers, call.Message.Text)
	}
	if len(answers) != 1 {
		t.Fatalf("answers=%q, want one", answers)
	}
	direct, err := f.driver.OpenDirect(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if got := postsIn(f.driver, direct); len(got) != 0 {
		t.Fatalf("private posts=%q, want none", got)
	}

	var receipts int
	if err := f.fe.Outbox.Store.DB.QueryRowContext(context.Background(), `SELECT count(*) FROM chat_notices WHERE client = ? AND message = ?`,
		f.fe.Name, "dashboard-delivered:"+c.ID).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if receipts != 0 {
		t.Fatalf("delivery receipts=%d after a failed private message, want none", receipts)
	}
}
