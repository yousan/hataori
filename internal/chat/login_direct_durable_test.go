package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// codeRelay is the recording fake relay that, while refuse is set, takes no
// code: it records the attempt and fails with relayErr.
type codeRelay struct {
	*fakeRelay
	refuse atomic.Bool
}

func (r *codeRelay) Code(ctx context.Context, from, agentName string, outage int64, code string) error {
	r.fakeRelay.Code(ctx, from, agentName, outage, code)
	if r.refuse.Load() {
		return errors.New(relayErr)
	}
	return nil
}

// Synthetic codes the owner and others send in direct messages, unique to
// each run, reach the login relay only when the owner sends one while
// exactly one login waits for it, and nothing durable: no byte of the
// store's database or of any SQLite sidecar next to it, no row of any
// table, no log line, no post or edit in any conversation, the owner's
// direct conversation included. The replies are the owner's language and
// never echo a code. A reopened store sends no code to the relay and shows
// no login that was not restored. A failure names the boundary, the code's
// kind and the file relative to the disposable root, never a code, file
// bytes or a path.
//
// The codes go through the front end's direct-message branches only; the
// worker relay, its producer and codes sent as replies are not covered here.
func TestLoginDirectCodesLeaveNoDurableBytes(t *testing.T) {
	en := []string{
		"Not waiting for a code.",
		"More than one login waits for a code: send it as a reply to the message whose link you used.",
		"The code was not taken: " + relayErr,
		"The code was refused: Invalid code.",
		"Logged in again.",
	}
	ja := []string{
		"コードは待っていません。",
		"コードを待っているログインが複数あります。使ったリンクのメッセージへの返信としてコードを送ってください。",
		"コードを受け付けられませんでした: " + relayErr,
		"コードが拒否されました: Invalid code.",
		"再ログインしました。",
	}
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			markers := map[string]string{
				"ignored":  syntheticMarker(t, "IGNOREDCODE"),  // from others, or with no single login waiting
				"untaken":  syntheticMarker(t, "UNTAKENCODE"),  // the relay takes no code
				"refused":  syntheticMarker(t, "REFUSEDCODE"),  // the relay takes it, the login refuses it
				"accepted": syntheticMarker(t, "ACCEPTEDCODE"), // the relay takes it, the login ends
			}
			root := t.TempDir()
			d := fake.New()
			lb := &logBuf{}
			r := &codeRelay{fakeRelay: &fakeRelay{}}
			f, closeFront := openDirectFront(t, root, d, lb, lc.instance, lc.person, r)
			a, b := f.twoThreads(t)
			f.lost(t, a, 1)
			f.stopped(t, b, 1)
			f.waitFirst(t, "the alert", func(m surface.Message) bool { return strings.Contains(m.Text, "#2 second") })
			alerted, _ := f.dmPosts()

			send := func(in surface.Inbound) { f.fe.Message(in) }
			fromOwner := func(code string) { send(d.InjectDirect(owner, code)) }

			// Nothing waits for a code yet.
			fromOwner(markers["ignored"])
			// Someone else in their own direct conversation, and a bot with
			// the owner's id in the owner's: neither is answered.
			send(d.InjectDirect(outsider, markers["ignored"]))
			send(d.InjectWith(f.dm(), fake.Bot(owner), markers["ignored"], func(in *surface.Inbound) { in.Direct = true }))
			// Two logins wait: the code is for neither.
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 2, Link: link, Expires: loginDeadline})
			fromOwner(markers["ignored"])
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 2, Done: relay.Restored})
			if _, codes := r.got(); len(codes) != 0 {
				t.Errorf("%d codes reached the relay before one login waited alone", len(codes))
			}
			// One login waits: the relay takes no code, then refuses one,
			// then the login ends with the last.
			r.refuse.Store(true)
			fromOwner(markers["untaken"])
			r.refuse.Store(false)
			fromOwner(markers["refused"])
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Refused: "Invalid code."})
			fromOwner(markers["accepted"])
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.LoggedIn})

			from := f.fe.from(fake.Person(owner))
			var want []string
			for _, kind := range []string{"untaken", "refused", "accepted"} {
				want = append(want, fmt.Sprintf("%s agent#1 %s", from, markers[kind]))
			}
			if starts, codes := r.got(); !slices.Equal(codes, want) || len(starts) != 0 {
				t.Errorf("the relay got %d codes and %d starts, want the untaken, refused and accepted codes in order and no start",
					len(codes), len(starts))
				for _, c := range codes {
					for _, kind := range sortedKinds(markers) {
						if strings.HasSuffix(c, " "+markers[kind]) {
							t.Errorf("the relay got the %s code", kind)
						}
					}
				}
			}
			posts, _ := f.dmPosts()
			var replies []string
			for _, p := range posts[len(alerted):] {
				replies = append(replies, p.Message.Text)
			}
			wantReplies := map[bool][]string{false: en, true: ja}[lc.ja]
			if !slices.Equal(replies, wantReplies) {
				if hasMarker(strings.Join(replies, "\n"), markers) {
					t.Error("a reply echoes a code")
				}
				t.Errorf("%d replies, want %d in the owner's language:\n%q\nwant\n%q",
					len(replies), len(wantReplies), redactMarkers(replies, markers), wantReplies)
			}
			convs := []surface.Conversation{chanConv, {Channel: "c9"}, f.conv(a), f.conv(b), f.dm()}
			if c, err := d.OpenDirect(context.Background(), outsider); err == nil {
				convs = append(convs, c)
			} else {
				t.Fatal(err)
			}
			// The login loop edits the message after the last update: it asks
			// for a new link again, the outage still open.
			startTail := map[bool]string{false: "Press the button for a sign-in link.", true: "ボタンを押すとサインインリンクを作ります。"}[lc.ja]
			shown := f.waitFirst(t, "the message after the login", func(m surface.Message) bool {
				return strings.HasSuffix(m.Text, startTail) && !strings.Contains(m.Text, link)
			})
			noPostedMarkers(t, "after the codes", d, convs, markers)
			observeNoDurableMarkers(t, "after the codes", root, f.fe.Outbox.Store, lb, markers)

			// An orderly close, and the same store opened again by a new
			// front end, with a new relay, on the same surface.
			closeFront()
			observeNoDurableMarkers(t, "after close", root, nil, lb, markers)
			before := len(d.Calls(f.dm()))
			r = &codeRelay{fakeRelay: &fakeRelay{}}
			f, _ = openDirectFront(t, root, d, lb, lc.instance, lc.person, r)
			waitFor(t, "the message shown again", func() bool { return len(d.Calls(f.dm())) > before })
			observeNoDurableMarkers(t, "after reopen", root, f.fe.Outbox.Store, lb, markers)
			noPostedMarkers(t, "after reopen", d, convs, markers)
			if starts, codes := r.got(); len(codes) != 0 || len(starts) != 0 {
				t.Errorf("the reopened front end sent %d codes and %d starts to the relay", len(codes), len(starts))
			}
			// The login is no more restored than before: the same message,
			// edited to what it showed, and no new post.
			if after, m := f.dmPosts(); len(after) != len(posts) || m.Text != shown.Text {
				t.Errorf("%d posts after the reopen, want %d, the message edited to what it showed", len(after), len(posts))
			}
			var closed bool
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT closed FROM chat_logins WHERE client = ? AND outage = 1`, f.fe.Name).Scan(&closed); err != nil {
				t.Fatal(redact(err, root))
			}
			if closed {
				t.Error("the reopened store closed the outage")
			}
		})
	}
}

// noPostedMarkers fails the test when a marker is in a call of the driver
// in one of convs.
func noPostedMarkers(t *testing.T, boundary string, d *fake.Driver, convs []surface.Conversation, markers map[string]string) {
	t.Helper()
	for i, conv := range convs {
		for _, c := range d.Calls(conv) {
			for _, kind := range sortedKinds(markers) {
				if strings.Contains(c.Message.Text, markers[kind]) {
					t.Errorf("%s: the %s code is in a %v call in conversation %d", boundary, kind, c.Op, i)
				}
			}
		}
	}
}

// redactMarkers is texts with each marker replaced by its kind.
func redactMarkers(texts []string, markers map[string]string) []string {
	out := make([]string, len(texts))
	for i, s := range texts {
		for kind, m := range markers {
			s = strings.ReplaceAll(s, m, "<"+kind+" code>")
		}
		out[i] = s
	}
	return out
}

// openDirectFront is openDurableFront with the login relay r in place of a
// fakeRelay, set before anything runs.
func openDirectFront(t *testing.T, root string, d *fake.Driver, lb *logBuf, instance, person string, r LoginRelay) (f *front, closeFront func()) {
	t.Helper()
	st := openDisposableStore(t, root)
	lg := slog.New(slog.NewTextHandler(lb, nil))
	runner := &starts{}
	fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: testPeople(), Log: lg, Instance: "test-instance", Relay: r,
		Outbox: &Outbox{Store: st, Client: "chat", Driver: d, People: testPeople(), Log: lg, Retry: 5 * time.Millisecond},
		Scopes: map[string]Scope{channel: {Enabled: true}, "off": {}}}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: runner, Workspaces: workspaces{},
		People: testPeople(),
		Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat", ShowIn: []string{"chat:c9"}}, "off": {Owner: "chat"}},
		Owners: map[string]control.ScopeOwner{"chat": fe}}
	fe.API = c.As
	f = &front{fe: fe, driver: d, runner: runner, log: lb, core: c}
	reportLanguage(f, instance, person)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { fe.Outbox.Run(ctx); close(done) }()
	stopLoops := f.running(t)
	var once sync.Once
	closeFront = func() {
		once.Do(func() {
			stopLoops()
			cancel()
			<-done
			if err := st.Close(); err != nil {
				t.Errorf("closing the store: %v", redact(err, root))
			}
		})
	}
	t.Cleanup(closeFront)
	return f, closeFront
}
