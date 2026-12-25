package chat

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// account is a driver that knows its account's name.
type account struct{ *fake.Driver }

func (account) AccountName() string { return "helper" }

// Once connected, one line says as whom and which channels are served; a
// channel the service refuses is an error that names the config key and
// leaves the others served. The line comes again only when it changed
// (#3053).
func TestServingIsLogged(t *testing.T) {
	d := fake.New()
	d.SetName(surface.Conversation{Channel: "c1"}, "#one")
	d.SetName(surface.Conversation{Channel: "c2"}, "#two")
	lb := &logBuf{}
	fe := &FrontEnd{Name: "chat", Driver: account{d}, People: testPeople(), Log: slog.New(slog.NewTextHandler(lb, nil)),
		API: func(control.Caller) control.API { return &nameAPI{} },
		Scopes: map[string]Scope{
			"c1": {Enabled: true, Setting: "scopes[0].key"},
			"c2": {Enabled: true, Setting: "scopes[1].key"},
			"c3": {Setting: "scopes[2].key"}, // not enabled
		}}
	count := func(want string, n int) {
		t.Helper()
		if got := strings.Count(strings.Join(lb.lines(), "\n"), want); got != n {
			t.Fatalf("%q logged %d times, want %d:\n%s", want, got, n, strings.Join(lb.lines(), "\n"))
		}
	}
	fe.nameScopes(context.Background())
	fe.nameScopes(context.Background())
	count(`level=INFO msg="connected as helper, serving #one, #two"`, 1)

	d.Fail(fake.OpName, 1, fmt.Errorf("no such channel: %w", surface.ErrRefused)) // c1's
	fe.nameScopes(context.Background())
	count("level=ERROR", 1)
	count("scopes[0].key", 1)
	count(`msg="connected as helper, serving #two"`, 1)

	d.Fail(fake.OpName, 1, fmt.Errorf("the network is down")) // may pass: still served
	fe.nameScopes(context.Background())
	count("level=ERROR", 1)
	count(`msg="connected as helper, serving c1, #two"`, 1)

	d.Fail(fake.OpName, 3, surface.ErrRefused)
	fe.nameScopes(context.Background())
	count("level=ERROR", 3)
	count("serving no channel", 1)
}
