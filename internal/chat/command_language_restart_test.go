package chat

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The scopes of the restart tests: enChannel is configured in English and
// jaChannel overrides it with Japanese, both under an English instance.
const (
	enChannel = "lang-en"
	jaChannel = "lang-ja"
)

// opaqueTitle is a thread's first line made of words a translation would
// touch: a state name, a catalog wrapper and a template action. Every
// status reply shows it as it is.
const opaqueTitle = "running idle Threads here: {{.state}} #42"

// machineID is the machine a thread of the restart tests is placed on: an
// identifier, shown as it is in every language.
const machineID = "local"

// langConfig is the configuration the front end is opened with, the same
// at each start: the instance's language and each scope's.
type langConfig struct {
	instance string
	scopes   map[string]string // channel -> the scope's language
}

// langFront is a front end, its core and its store, that can be shut and
// opened again on the same root and surface, as a restarted daemon is.
type langFront struct {
	*front
	stop func()
}

// openLangFront opens the front end of cfg on the store at root, with d
// as its surface and a runner of its own, as a daemon started on that
// store does.
func openLangFront(t *testing.T, root string, d *fake.Driver, lb *logBuf, cfg langConfig) *langFront {
	t.Helper()
	st := openStore(t, root)
	lg := slog.New(slog.NewTextHandler(lb, nil))
	var members []string
	feScopes := map[string]Scope{}
	coreScopes := map[string]core.Scope{}
	for ch, language := range cfg.scopes {
		members = append(members, ch)
		feScopes[ch] = Scope{Enabled: true, Language: language}
		coreScopes[ch] = core.Scope{Enabled: true, Owner: "chat"}
	}
	in := map[string][]string{}
	for _, ch := range members {
		in[ch] = []string{"hook"}
	}
	dir := func() *people.Directory {
		return people.New([]people.Person{{Name: "owner", IDs: []string{"chat:" + owner}}, {Name: "hook", IDs: []string{"chat:" + hook}}},
			"owner", in)
	}
	r := &starts{}
	fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: dir(), Log: lg, Language: cfg.instance,
		Outbox: &Outbox{Store: st, Client: "chat", Driver: d, People: dir(), Log: lg, Retry: 5 * time.Millisecond},
		Scopes: feScopes}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: r, Workspaces: workspaces{},
		People: dir(), Scopes: coreScopes, Owners: map[string]control.ScopeOwner{"chat": fe}}
	fe.API = c.As
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { fe.Outbox.Run(ctx); close(done) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		<-done
		st.Close()
	}
	t.Cleanup(stop)
	return &langFront{front: &front{fe: fe, driver: d, runner: r, log: lb, core: c}, stop: stop}
}

// serviceLocale sets the process locale to locale, as a service manager
// would for the daemon: it is no setting of hataori.
func serviceLocale(t *testing.T, locale string) {
	t.Helper()
	for _, v := range []string{"LANG", "LC_ALL", "LC_MESSAGES", "LANGUAGE"} {
		t.Setenv(v, locale)
	}
}

// newThreadIn starts a thread with /new in ch, keyed by key, and returns
// its id, its chat thread and the reply to /new.
func (f *langFront) newThreadIn(t *testing.T, ch, key string) (control.ThreadID, surface.Conversation, string) {
	t.Helper()
	conv := surface.Conversation{Channel: ch}
	before := len(f.opened(ch))
	reply := f.commandReply(t, conv, key, newCommand, newArgs(opaqueTitle+"\n\nThe body.")...)
	opened := f.opened(ch)
	if len(opened) != before+1 {
		t.Fatalf("/new %s in %s opened %d threads, want one", key, ch, len(opened)-before)
	}
	th := opened[before]
	api := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{ch}, May: control.OpRead})
	ti, ok, err := f.fe.threadIn(context.Background(), api, th)
	if err != nil || !ok {
		t.Fatalf("no thread linked to %+v: %v", th, err)
	}
	return ti.ID, th, reply
}

// opened returns the chat threads opened in ch, oldest first.
func (f *langFront) opened(ch string) []surface.Conversation {
	var out []surface.Conversation
	for _, c := range f.driver.Calls(surface.Conversation{Channel: ch}) {
		if c.Op == fake.OpOpenThread {
			out = append(out, c.Opened)
		}
	}
	return out
}

// threadState puts thread id and its session in state, as the agent's
// events would: a turn starts (running) or ends (idle).
func (f *langFront) threadState(t *testing.T, id control.ThreadID, state control.State) {
	t.Helper()
	for _, q := range []string{`UPDATE sessions SET state = ? WHERE thread_id = ?`, `UPDATE threads SET state = ? WHERE id = ?`} {
		res, err := f.core.Store.DB.Exec(q, string(state), int64(id))
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatalf("thread %d: %s changed no row", id, q)
		}
	}
}

// interrupts is how many times this start's runner was asked to stop a
// turn.
func (f *langFront) interrupts() int {
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	return f.runner.stops
}

// settledAt writes a marker row of event ev in conv and waits until it is
// posted, so that everything written in conv before it is posted too. Each
// call needs an event of its own: Outbox.Sent finds an event in any
// conversation.
func (f *langFront) settledAt(t *testing.T, conv surface.Conversation, ev uint64) {
	t.Helper()
	if err := f.fe.Outbox.Write(context.Background(), row(ev, 0, conv, "marker")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the marker", func() bool { _, ok, _ := f.fe.Outbox.Sent(context.Background(), ev, 0); return ok })
}

// repliesTo returns every reply posted in conv to the command keyed by key.
func repliesTo(d *fake.Driver, conv surface.Conversation, key string) []string {
	var out []string
	for _, c := range d.Calls(conv) {
		if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == key {
			out = append(out, c.Message.Text)
		}
	}
	return out
}

// langWords is what the command replies of one language are, by catalog
// entry, for thread n.
type langWords struct {
	started, stopped, notRunning, threadStatus, channelStatus func(n control.ThreadID) string
}

var englishWords = langWords{
	started:      func(n control.ThreadID) string { return fmt.Sprintf("Started thread #%d.", n) },
	stopped:      func(n control.ThreadID) string { return fmt.Sprintf("Stopped the running turn of thread #%d.", n) },
	notRunning:   func(n control.ThreadID) string { return fmt.Sprintf("Thread #%d has no running turn: it is idle.", n) },
	threadStatus: func(n control.ThreadID) string { return fmt.Sprintf("Thread #%d: running\nMachine: %s", n, machineID) },
	channelStatus: func(n control.ThreadID) string {
		return fmt.Sprintf("Threads here:\n#%d running on %s: %s", n, machineID, opaqueTitle)
	},
}

var japaneseWords = langWords{
	started: func(n control.ThreadID) string { return fmt.Sprintf("スレッド #%d を開始しました。", n) },
	stopped: func(n control.ThreadID) string {
		return fmt.Sprintf("スレッド #%d の実行中のターンを停止しました。", n)
	},
	notRunning: func(n control.ThreadID) string {
		return fmt.Sprintf("スレッド #%d に実行中のターンはありません。状態: 待機中。", n)
	},
	threadStatus: func(n control.ThreadID) string {
		return fmt.Sprintf("スレッド #%d: 実行中\nマシン: %s", n, machineID)
	},
	channelStatus: func(n control.ThreadID) string {
		return fmt.Sprintf("ここのスレッド:\n#%d 実行中、マシン %s: %s", n, machineID, opaqueTitle)
	},
}

// langCase is one channel of a restart run and the words its replies are
// in.
type langCase struct {
	name    string
	channel string
	words   langWords
}

// checkReply fails, naming what, when got is not want.
func checkReply(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// runRestart drives /new, /status and /stop in each case's channel through
// the front end of cfg, restarts it on the same store, and checks that a
// /stop delivered again after a new turn started stops nothing and answers
// nothing, while a fresh /stop and /status answer in each channel's
// language as it is configured.
func runRestart(t *testing.T, cfg langConfig, cases []langCase) {
	t.Helper()
	root := t.TempDir()
	d, lb := fake.New(), &logBuf{}
	f := openLangFront(t, root, d, lb, cfg)

	type thread struct {
		id   control.ThreadID
		conv surface.Conversation
	}
	threads := map[string]thread{}
	retained := map[string]surface.Command{}
	for _, c := range cases {
		id, conv, started := f.newThreadIn(t, c.channel, "new-"+c.name)
		threads[c.name] = thread{id, conv}
		checkReply(t, c.name+": /new reply before the restart", started, c.words.started(id))
		f.threadState(t, id, control.Running)
		checkReply(t, c.name+": /status in the thread before the restart",
			f.commandReply(t, conv, "status-thread-"+c.name, statusCommand), c.words.threadStatus(id))
		checkReply(t, c.name+": /status in the channel before the restart",
			f.commandReply(t, surface.Conversation{Channel: c.channel}, "status-channel-"+c.name, statusCommand), c.words.channelStatus(id))
		before := f.interrupts()
		checkReply(t, c.name+": /stop reply before the restart",
			f.commandReply(t, conv, "stop-"+c.name, stopCommand), c.words.stopped(id))
		if n := f.interrupts() - before; n != 1 {
			t.Fatalf("%s: the first /stop interrupted %d turns, want 1", c.name, n)
		}
		retained[c.name] = surface.Command{Conv: conv, Author: fake.Webhook(hook), ID: "stop-" + c.name, Name: stopCommand,
			Reply: &surface.MessageRef{Conv: conv, ID: "stop-" + c.name}}
		f.threadState(t, id, control.Idle) // the stopped turn ended
	}

	f.stop()
	f = openLangFront(t, root, d, lb, cfg)

	for i, c := range cases {
		th := threads[c.name]
		// A later turn starts in the thread the retained /stop was used in.
		f.deliver(th.conv, fake.Webhook(hook), "the next turn")
		waitFor(t, c.name+": the next turn's input at the runner", func() bool {
			for _, s := range f.runner.handed() {
				if s == "deliver the next turn" {
					return true
				}
			}
			return false
		})
		f.threadState(t, th.id, control.Running)

		f.fe.Command(retained[c.name]) // delivered again after the restart
		f.settledAt(t, th.conv, uint64(1<<41+i))
		if n := f.interrupts(); n != 0 {
			t.Errorf("%s: the retained /stop delivered again after the restart interrupted %d turns, want none: it stopped the later turn", c.name, n)
		}
		if got := repliesTo(d, th.conv, "stop-"+c.name); len(got) != 1 {
			t.Errorf("%s: replies to the retained /stop after the restart %q, want only the first", c.name, got)
		}

		checkReply(t, c.name+": /status in the thread after the restart",
			f.commandReply(t, th.conv, "status-thread-again-"+c.name, statusCommand), c.words.threadStatus(th.id))
		checkReply(t, c.name+": /stop fresh after the restart",
			f.commandReply(t, th.conv, "stop-fresh-"+c.name, stopCommand), c.words.stopped(th.id))
		if n := f.interrupts(); n != 1 {
			t.Errorf("%s: the fresh /stop after the restart interrupted %d turns, want 1", c.name, n)
		}
		f.threadState(t, th.id, control.Idle)
		checkReply(t, c.name+": /stop with no running turn after the restart",
			f.commandReply(t, th.conv, "stop-idle-"+c.name, stopCommand), c.words.notRunning(th.id))
		f.threadState(t, th.id, control.Running)
		checkReply(t, c.name+": /status in the channel after the restart",
			f.commandReply(t, surface.Conversation{Channel: c.channel}, "status-channel-again-"+c.name, statusCommand), c.words.channelStatus(th.id))
		f.runner.mu.Lock()
		f.runner.stops = 0
		f.runner.mu.Unlock()
	}
}

// An English scope and a Japanese override under an English instance: the
// merged /status and /stop replies are each in their scope's language
// before and after a restart on the same store, with the thread's title
// as it is; a /stop delivered again after the restart, once a later turn
// has started, stops nothing and answers nothing. The service locale,
// either way, changes no reply.
func TestCommandLanguageAndRetainedStopSurviveRestart(t *testing.T) {
	for _, locale := range []string{"ja_JP.UTF-8", "en_US.UTF-8"} {
		t.Run(locale, func(t *testing.T) {
			serviceLocale(t, locale)
			runRestart(t, langConfig{instance: "en", scopes: map[string]string{enChannel: "en", jaChannel: "ja"}}, []langCase{
				{"english scope", enChannel, englishWords},
				{"japanese override", jaChannel, japaneseWords},
			})
		})
	}
}

// With no language set on the instance or any scope, every reply is the
// English it was before the catalog, byte for byte, before and after a
// restart, also under a Japanese service locale.
func TestCommandRepliesWithoutLanguageStayEnglishThroughRestart(t *testing.T) {
	serviceLocale(t, "ja_JP.UTF-8")
	runRestart(t, langConfig{scopes: map[string]string{enChannel: "", jaChannel: ""}}, []langCase{
		{"first scope", enChannel, englishWords},
		{"second scope", jaChannel, englishWords},
	})
}
