package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A trigger without machine: that the core refuses is answered once, in
// the scope's language, and the channel goes on past it: a trigger after
// it is handled with no config change and no restart (#2546).
func TestRefusedStartWithoutMachineIsAnsweredOnce(t *testing.T) {
	const repo = " repo:https://example.com/r.git "
	for _, tc := range []struct {
		name    string
		refuse  func(*core.Core)
		trigger string
		reason  string
		// starts says whether a valid trigger can start without a config
		// change: a scope whose machines exclude local starts nothing.
		starts bool
	}{
		{"local agents", func(c *core.Core) {
			c.Agents = map[string]core.AgentDefaults{"agent": {}, "other": {}}
			c.LocalAgents = []string{"agent"}
		}, "!go agent:other" + repo + "forbidden", "machines[].agents", true},
		{"scope machines", func(c *core.Core) {
			sc := c.Scopes[channel]
			sc.Machines = []string{}
			c.Scopes[channel] = sc
		}, "!go" + repo + "forbidden", "worker placement is not available", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: "ja"}}
			})
			tc.refuse(f.core)
			// Establish the channel cursor before the messages arrive.
			f.fe.catchUp(ctx, chanConv)
			refused := f.driver.Inject(chanConv, fake.Person(owner), tc.trigger)
			next := f.driver.Inject(chanConv, fake.Person(owner), "!go"+repo+"next")
			f.fe.catchUp(ctx, chanConv)
			if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != next.Cursor {
				t.Fatal("the refused trigger held the channel's later message back")
			}
			// Delivered again, by the service or by a catch-up after a
			// restart, the refusal is not answered a second time.
			f.fe.Message(refused)
			if err := f.fe.handle(refused); err != nil {
				t.Fatalf("delivered again: %v", err)
			}
			f.fe.catchUp(ctx, chanConv)
			f.settled(t, chanConv)
			posts := postsIn(f.driver, chanConv)
			wantPosts := 2 // the refusal and the marker
			if !tc.starts {
				wantPosts = 3 // the next trigger is refused too
			}
			if len(posts) != wantPosts || posts[len(posts)-1] != "marker" {
				t.Fatalf("posts %q, want %d", posts, wantPosts)
			}
			for _, p := range posts[:len(posts)-1] {
				if !strings.HasPrefix(p, "何も開始していません: ") || !strings.Contains(p, tc.reason) {
					t.Fatalf("refusal %q, want the Japanese refusal naming %q", p, tc.reason)
				}
			}
			launches := f.runner.all()
			if tc.starts {
				if len(f.threads()) != 1 || len(launches) != 1 || launches[0].Key != next.Ref.ID || launches[0].Input.Text != "next" {
					t.Fatalf("opened %d threads and launched %+v, want the next trigger only", len(f.threads()), launches)
				}
				return
			}
			if len(f.threads()) != 0 || len(launches) != 0 {
				t.Fatalf("opened %d threads and launched %+v, want none", len(f.threads()), launches)
			}
			// Once the config lets the scope start on local, a new trigger
			// starts, and the refused ones stay answered.
			sc := f.core.Scopes[channel]
			sc.Machines = nil
			f.core.Scopes[channel] = sc
			last := f.deliver(chanConv, fake.Person(owner), "!go"+repo+"after the fix")
			f.fe.catchUp(ctx, chanConv)
			launches = f.runner.all()
			if len(f.threads()) != 1 || len(launches) != 1 || launches[0].Key != last.Ref.ID {
				t.Fatalf("opened %d threads and launched %+v, want the trigger after the fix only", len(f.threads()), launches)
			}
		})
	}
}
