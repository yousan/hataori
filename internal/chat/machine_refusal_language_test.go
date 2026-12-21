package chat

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// These are normalized fake API errors, not captures of a service's output.
type machineRefusalAPI struct {
	control.API
	err    error
	starts *[]control.StartRequest
}

func (a machineRefusalAPI) Start(_ context.Context, r control.StartRequest) (control.ThreadID, error) {
	*a.starts = append(*a.starts, r)
	return 0, a.err
}

type machineRefusalWorkspaces struct {
	workspaces
	made int
}

func (w *machineRefusalWorkspaces) Make(context.Context, control.ThreadID, string, func(core.Placement) error) (string, error) {
	w.made++
	return "unexpected workspace", nil
}

func (w *machineRefusalWorkspaces) Confined(context.Context, control.ThreadID, string) (string, error) {
	w.made++
	return "unexpected confined workspace", nil
}

// Both entry points must handle a pre-thread refusal, leaving its reason
// opaque and its outbox identity stable across deliveries and scope languages.
// Removing the refusal guard must fail too: these calls must return nil.
func TestMachineStartRefusalLanguage(t *testing.T) {
	for _, refusal := range []struct {
		name string
		err  error
	}{
		{"session", session.ErrRefused},
		{"surface", surface.ErrRefused},
	} {
		for _, entry := range []string{"native", "textual"} {
			for _, language := range []string{"", "en", "ja"} {
				t.Run(refusal.name+"/"+entry+"/language="+language, func(t *testing.T) {
					f := newFront(t, workspaces{}, func(fe *FrontEnd) {
						fe.Scopes = map[string]Scope{
							channel: {Enabled: true, Language: language},
							"c2":    {Enabled: true, Language: "ja"},
						}
						if language == "ja" {
							fe.Scopes["c2"] = Scope{Enabled: true}
						}
					})
					limits := f.driver.Limits()
					limits.Commands = entry == "native"
					f.driver.SetLimits(limits)
					ws := &machineRefusalWorkspaces{}
					f.core.Workspaces = ws
					var starts []control.StartRequest
					api := f.fe.API
					// A multiline, template-like reason containing English prose
					// must remain byte-for-byte intact, including whitespace.
					err := fmt.Errorf("opaque {{.reason}}: %w\nunknown effort {{printf \"%%s\" .machine}}\r\n末尾  ", refusal.err)
					f.fe.API = func(c control.Caller) control.API {
						return machineRefusalAPI{API: api(c), err: err, starts: &starts}
					}
					for _, ch := range []string{channel, "c2"} {
						conv := surface.Conversation{Channel: ch}
						var deliver func() error
						var reply surface.MessageRef
						key := "machine-refusal"
						wantStart := control.StartRequest{Machine: "local", Scope: ch, Repo: "https://example.com/r.git", Input: control.Input{Text: "do it"}}
						if entry == "native" {
							reply = surface.MessageRef{Conv: conv, ID: "private-reply"}
							c := surface.Command{Conv: conv, Author: fake.Person(owner), ID: key, Name: newCommand,
								Args: append(newArgs("do it"), surface.Arg{Name: "machine", Value: "local"}), Reply: &reply}
							key = commandKey + key
							deliver = func() error { return f.fe.command(context.Background(), c) }
						} else {
							in := f.driver.Inject(conv, fake.Person(owner), "!go new machine:local repo:https://example.com/r.git do it")
							key, reply = in.Ref.ID, in.Ref
							wantStart.Since = in.Time
							deliver = func() error { return f.fe.handle(in) }
						}
						wantStart.Key = key
						before := len(starts)
						var part int
						for delivery := range 3 {
							if err := deliver(); err != nil {
								t.Fatalf("%s delivery %d left refusal unhandled: %v", ch, delivery, err)
							}
							// Read the identity from the original trigger, rather than
							// assuming this is the first record in the shared outbox.
							if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT rowid FROM chat_triggers WHERE client = ? AND channel = ? AND message = ?`,
								f.fe.Name, ch, key).Scan(&part); err != nil {
								t.Fatal(err)
							}
							waitFor(t, "the refusal to be sent", func() bool {
								_, sent, err := f.fe.Outbox.Sent(context.Background(), 0, part)
								if err != nil {
									t.Fatal(err)
								}
								return sent
							})
						}
						if got := starts[before:]; len(got) != 3 {
							t.Fatalf("Start calls: %+v, want three refused attempts", got)
						} else {
							for _, r := range got {
								if !reflect.DeepEqual(r, wantStart) {
									t.Errorf("Start request %+v, want %+v", r, wantStart)
								}
							}
						}
						prefix := "Nothing was started: "
						if f.fe.Scopes[ch].Language == "ja" {
							prefix = "何も開始していません: "
						}
						var posts []fake.Call
						for _, c := range f.driver.Calls(conv) {
							if c.Op == fake.OpOpenThread {
								t.Fatal("refusal opened a chat thread")
							}
							if c.Op == fake.OpPost {
								posts = append(posts, c)
							}
						}
						if len(posts) != 1 {
							t.Fatalf("posts %+v, want one refusal after redelivery", posts)
						}
						p := posts[0]
						if p.Message.Text != prefix+err.Error() || p.Message.ReplyTo == nil || *p.Message.ReplyTo != reply || p.Key != fmt.Sprintf("0.%d", part) {
							t.Errorf("post %+v, want text %q, reply %+v, key 0.%d", p, prefix+err.Error(), reply, part)
						}
					}
					var rows, threads int
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT (SELECT count(*) FROM chat_outbox), (SELECT count(*) FROM threads)`).Scan(&rows, &threads); err != nil {
						t.Fatal(err)
					}
					if rows != 2 || threads != 0 || ws.made != 0 || len(f.runner.all()) != 0 {
						t.Fatalf("outbox rows=%d, threads=%d, workspaces=%d, launches=%d", rows, threads, ws.made, len(f.runner.all()))
					}
				})
			}
		}
	}
}
