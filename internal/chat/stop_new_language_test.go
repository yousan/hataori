package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// stopAs is the core as one caller, with every thread read in state and
// Stop answered with err.
type stopAs struct {
	control.API
	state control.State
	err   error
}

func (a stopAs) Threads(ctx context.Context, filter control.Filter) ([]control.ThreadInfo, error) {
	ts, err := a.API.Threads(ctx, filter)
	for i := range ts {
		ts[i].State = a.state
	}
	return ts, err
}

func (a stopAs) Stop(context.Context, control.ThreadID, int64) error { return a.err }

// withStop makes the front end's core read every thread in state and
// answer Stop with err.
func (f *front) withStop(state control.State, err error) func() {
	real := f.fe.API
	f.fe.API = func(c control.Caller) control.API { return stopAs{API: real(c), state: state, err: err} }
	return func() { f.fe.API = real }
}

// commandReply has the hook use command name in conv, keyed by key, and
// returns the one reply to it posted there.
func (f *front) commandReply(t *testing.T, conv surface.Conversation, key, name string, args ...surface.Arg) string {
	t.Helper()
	f.command(conv, fake.Webhook(hook), key, name, args...)
	var replies []string
	waitFor(t, "the reply to "+key, func() bool {
		replies = nil
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == key {
				replies = append(replies, c.Message.Text)
			}
		}
		return len(replies) > 0
	})
	if len(replies) != 1 {
		t.Fatalf("replies to %s: %q, want one", key, replies)
	}
	return replies[0]
}

// stopNewReplies returns the reply to /new, and to /stop for each of its
// outcomes, by catalog entry: "not_running" with the thread idle, and
// "unknown_state" with it in a state the front end does not know.
func stopNewReplies(t *testing.T, f *front) (control.ThreadID, map[string]string) {
	t.Helper()
	got := map[string]string{}
	got["started"] = f.commandReply(t, chanConv, "k-new", newCommand, newArgs("do it")...)
	ths := f.threads()
	if len(ths) != 1 {
		t.Fatalf("%d threads", len(ths))
	}
	th := ths[0].Opened
	id := f.threadAt(t, th)
	got["not_thread"] = f.commandReply(t, chanConv, "k-none", stopCommand)
	for _, c := range []struct {
		name  string
		state control.State
		err   error
	}{
		{"pending", control.Running, fmt.Errorf("held: %w", control.ErrActionHeld)},
		{"not_interrupted", control.Running, fmt.Errorf("copy mode: %w", control.ErrNotInterrupted)},
		{"error", control.Running, errors.New("the store is gone")},
		{"stopped", control.Running, nil},
		{"not_running", control.Idle, nil},
		{"unknown_state", "dreaming", nil},
	} {
		restore := f.withStop(c.state, c.err)
		got[c.name] = f.commandReply(t, th, "k-"+c.name, stopCommand)
		restore()
	}
	return id, got
}

func stopNewEnglish(n control.ThreadID) map[string]string {
	return map[string]string{
		"started":         fmt.Sprintf("Started thread #%d.", n),
		"not_thread":      "This is no hataori thread: nothing was stopped.",
		"pending":         fmt.Sprintf("Stop for thread #%d is pending machine reconciliation. Nothing has been stopped yet.", n),
		"not_interrupted": fmt.Sprintf("Not stopped: the window of thread #%d's agent did not take the interrupt. The turn goes on.", n),
		"error":           "Not stopped: an error, which is in the log.",
		"stopped":         fmt.Sprintf("Stopped the running turn of thread #%d.", n),
		"not_running":     fmt.Sprintf("Thread #%d has no running turn: it is idle.", n),
		"unknown_state":   fmt.Sprintf("Thread #%d has no running turn: it is dreaming.", n),
	}
}

func stopNewJapanese(n control.ThreadID) map[string]string {
	return map[string]string{
		"started":         fmt.Sprintf("スレッド #%d を開始しました。", n),
		"not_thread":      "ここは hataori のスレッドではないため、何も停止していません。",
		"pending":         fmt.Sprintf("スレッド #%d の停止は、マシンの状態照合が済むまで保留中です。まだ何も停止していません。", n),
		"not_interrupted": fmt.Sprintf("停止していません。スレッド #%d のエージェントのウィンドウが割り込みを受け付けませんでした。ターンは継続中です。", n),
		"error":           "停止していません。エラーの詳細はログに記録されています。",
		"stopped":         fmt.Sprintf("スレッド #%d の実行中のターンを停止しました。", n),
		"not_running":     fmt.Sprintf("スレッド #%d に実行中のターンはありません。状態: 待機中。", n),
		"unknown_state":   fmt.Sprintf("スレッド #%d に実行中のターンはありません。状態: dreaming。", n),
	}
}

// With no language set anywhere, every /stop reply and the /new reply are
// the English they were before the catalog.
func TestStopAndNewRepliesWithoutLanguageAreUnchanged(t *testing.T) {
	f := newFront(t, workspaces{})
	id, got := stopNewReplies(t, f)
	checkReplies(t, got, stopNewEnglish(id))
}

// With ja on the channel's scope, or on the instance, every /stop reply
// and the /new reply are Japanese, with a known state in Japanese and an
// unknown one as it is; with en on the scope under a ja instance they stay
// English.
func TestStopAndNewRepliesFollowTheChannelsLanguage(t *testing.T) {
	for _, c := range []struct {
		name     string
		instance string
		scope    string
		want     func(control.ThreadID) map[string]string
	}{
		{"scope ja", "", "ja", stopNewJapanese},
		{"instance ja", "ja", "", stopNewJapanese},
		{"scope en under instance ja", "ja", "en", stopNewEnglish},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Language = c.instance
				sc := fe.Scopes[channel]
				sc.Language = c.scope
				fe.Scopes[channel] = sc
			})
			id, got := stopNewReplies(t, f)
			checkReplies(t, got, c.want(id))
		})
	}
}

// Another scope's language does not change the replies in this channel.
func TestStopAndNewRepliesIgnoreAnotherScopesLanguage(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes["c2"] = Scope{Enabled: true, Language: "ja"}
	})
	id, got := stopNewReplies(t, f)
	checkReplies(t, got, stopNewEnglish(id))
}
