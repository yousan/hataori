package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// The Stop button of #453 now belongs to the per-turn status card (#1439).

// quickLines polls cards promptly for the daemon at root and returns its latest front end.
func quickLines(t *testing.T, root string) func() *chat.FrontEnd {
	var fe *chat.FrontEnd
	hooksAt(t, root).frontEnd = func(f *chat.FrontEnd) {
		f.Tick = 20 * time.Millisecond
		fe = f
	}
	return func() *chat.FrontEnd { return fe }
}

// stopLine waits for the status card in th with its Stop choice.
func stopLine(t *testing.T, d *fakesurface.Driver, th surface.Conversation) (fakesurface.Call, string) {
	t.Helper()
	var line fakesurface.Call
	eventually(t, "the status card with its Stop button", 15*time.Second, func() bool {
		for _, c := range d.Calls(th) {
			if isStatusCardPost(c) && len(c.Message.Choices) == 1 && c.Message.Choices[0].Label == "Stop" {
				line = c
				return true
			}
		}
		return false
	})
	return line, line.Message.Choices[0].Token
}

// turnEnds waits up to within for the thread's n-th turn end.
func (r *chatRoot) turnEnds(t *testing.T, th surface.Conversation, n int, within time.Duration) map[string]any {
	t.Helper()
	var e []map[string]any
	eventually(t, "the turn's end", within, func() bool { e = r.events(t, "turn_ended", th); return len(e) >= n })
	return e[n-1]
}

// stillRunning fails if the thread ended a turn beyond its first n.
func (r *chatRoot) stillRunning(t *testing.T, th surface.Conversation, n int) {
	t.Helper()
	time.Sleep(time.Second)
	if e := r.events(t, "turn_ended", th); len(e) != n {
		t.Fatalf("turn ends %v, want %d", e, n)
	}
}

func TestStopButtonStopsAQuietTurn(t *testing.T) {
	r := newChatRoot(t, nil)
	quickLines(t, r.root)
	startDaemon(t, r.root)
	r.connected(t)
	// Retain the delayed interrupt fixture, but assert the durable final
	// card rather than requiring an intermediate render within its edit gate.
	r.driver.Inject(c1, fakesurface.Webhook(e2eHook), "!go repo:"+bareRepo(t)+" interrupt-delay 1s\ntool wait 60s\nreply never")
	th := r.thread(t, 0)
	line, token := stopLine(t, r.driver, th)
	start := time.Now()
	if err := r.driver.Press(line.Ref, e2eOwner, token); err != nil {
		t.Fatal(err)
	}
	if e := r.turnEnds(t, th, 1, 10*time.Second); e["reason"] != "interrupted" {
		t.Fatalf("the turn ended %v", e)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the turn ended %v after the press", took)
	}
	// The same message becomes one final outcome line, without buttons.
	final := regexp.MustCompile(`^stopped · [0-9]+ steps · [0-9]+m [0-9]{2}s$`)
	eventually(t, "the final stopped card without buttons", 15*time.Second, func() bool {
		for _, c := range r.driver.Calls(th) {
			if c.Op == fakesurface.OpEdit && c.Ref == line.Ref && final.MatchString(c.Message.Text) && len(c.Message.Choices) == 0 && len(c.Message.Links) == 0 {
				return true
			}
		}
		return false
	})
	var edits []fakesurface.Call
	for _, c := range r.driver.Calls(th) {
		if c.Op == fakesurface.OpDelete && c.Ref == line.Ref {
			t.Fatal("the finished card was deleted")
		}
		if c.Op == fakesurface.OpEdit && c.Ref == line.Ref {
			edits = append(edits, c)
		}
	}
	if len(edits) == 0 || len(edits[len(edits)-1].Message.Choices) != 0 || !final.MatchString(edits[len(edits)-1].Message.Text) {
		t.Fatalf("the card's edits %+v, want the final stopped outcome without buttons", edits)
	}
}

func TestStopButtonOfAGuestOrAnOutsiderStopsNothing(t *testing.T) {
	r := linkRoot(t, false) // ada the owner, grace in the scope but not the hook
	quickLines(t, r.root)
	startDaemonLog := startDaemonLog(t, r.root)
	r.connected(t)
	r.driver.Inject(c1, fakesurface.Person(e2eOwner), "!go repo:"+bareRepo(t)+" tool wait 60s\nreply never")
	th := r.thread(t, 0)
	line, token := stopLine(t, r.driver, th)
	for _, who := range []string{"x-9", "z-7"} {
		before := strings.Count(startDaemonLog(), "id="+who)
		calls := len(r.driver.Calls(th))
		if err := r.driver.Press(line.Ref, who, token); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the refusal in the log", 5*time.Second, func() bool { return strings.Count(startDaemonLog(), "id="+who) > before })
		r.stillRunning(t, th, 0)
		if n := strings.Count(startDaemonLog(), "id="+who) - before; n != 1 {
			t.Fatalf("%s: %d log lines with the id, want 1", who, n)
		}
		var accepted int
		key := "stopbtn:" + strings.TrimPrefix(token, "stopturn:")
		if err := r.db(t).QueryRow(`SELECT count(*) FROM chat_notices WHERE channel='' AND message=?`, key).Scan(&accepted); err != nil || accepted != 0 {
			t.Fatalf("%s's press created a stop record: %d, %v", who, accepted, err)
		}
		for _, c := range r.driver.Calls(th)[calls:] {
			if !sameRunningCardEdit(c, line) {
				t.Fatalf("%s's press changed more than the timed card: %+v", who, c)
			}
		}
	}
}

func TestStopButtonOfAnEndedTurnStopsNothing(t *testing.T) {
	t.Parallel()
	r := newChatRoot(t, nil)
	fe := quickLines(t, r.root)
	startDaemon(t, r.root)
	r.connected(t)
	r.driver.Inject(c1, fakesurface.Webhook(e2eHook), "!go repo:"+bareRepo(t)+" tool wait 1500ms\nreply first")
	th := r.thread(t, 0)
	line, token := stopLine(t, r.driver, th)
	r.posted(t, th, "first")
	r.turnEnds(t, th, 1, 15*time.Second)
	r.driver.Inject(th, fakesurface.Webhook(e2eHook), "tool wait 60s\nreply never")
	eventually(t, "the second turn", 15*time.Second, func() bool { return len(r.events(t, "tool_started", th)) == 2 })
	// The first turn's button, as a client with an old view still has it.
	fe().Choice(surface.Selection{Ref: line.Ref, Author: fakesurface.Person(e2eOwner), Token: token, Tokens: []string{token}})
	r.stillRunning(t, th, 1)
}

func TestStopButtonShownBeforeARestartStopsItsTurn(t *testing.T) {
	t.Parallel()
	r := newChatRoot(t, nil)
	quickLines(t, r.root)
	stop, _ := runDaemonLog(t, r.root)
	r.connected(t)
	r.driver.Inject(c1, fakesurface.Webhook(e2eHook), "!go repo:"+bareRepo(t)+" tool wait 60s\nreply never")
	th := r.thread(t, 0)
	line, token := stopLine(t, r.driver, th)
	stop()
	runDaemonLog(t, r.root)
	r.connected(t)
	if err := r.driver.Press(line.Ref, e2eOwner, token); err != nil {
		t.Fatal(err)
	}
	if e := r.turnEnds(t, th, 1, 10*time.Second); e["reason"] != "interrupted" {
		t.Fatalf("the turn ended %v", e)
	}
}

// stopAfter is the API of a front end whose Stop calls wait: each sends its
// turn on called, then waits until go_ is closed before it reaches the core.
type stopAfter struct {
	control.API
	called chan<- int64
	go_    <-chan struct{}
}

func (a stopAfter) Stop(ctx context.Context, id control.ThreadID, turn int64) error {
	a.called <- turn
	<-a.go_
	return a.API.Stop(ctx, id, turn)
}

// #457: a press whose turn ends, and the next turn starts, after the front
// end looked the turn up and before its Stop reaches the core stops
// nothing. The later turn keeps running.
func TestStopButtonOfATurnThatEndsBeforeTheCallStopsNothing(t *testing.T) {
	t.Parallel()
	called, go_ := make(chan int64, 1), make(chan struct{})
	var fe *chat.FrontEnd
	r := newChatRoot(t, nil)
	hooksAt(t, r.root).frontEnd = func(f *chat.FrontEnd) {
		f.Tick = 20 * time.Millisecond
		api := f.API
		f.API = func(c control.Caller) control.API { return stopAfter{API: api(c), called: called, go_: go_} }
		fe = f
	}
	startDaemon(t, r.root)
	r.connected(t)
	r.driver.Inject(c1, fakesurface.Webhook(e2eHook), "!go repo:"+bareRepo(t)+" tool wait 2s\nreply first")
	th := r.thread(t, 0)
	line, token := stopLine(t, r.driver, th)
	pressed := make(chan struct{})
	go func() {
		defer close(pressed)
		fe.Choice(surface.Selection{Ref: line.Ref, Author: fakesurface.Person(e2eOwner), Token: token, Tokens: []string{token}})
	}()
	var turn int64
	select {
	case turn = <-called:
	case <-time.After(15 * time.Second):
		t.Fatal("the press did not call Stop")
	}
	// After the lookup, before the call: the turn ends and the next starts.
	r.turnEnds(t, th, 1, 15*time.Second)
	r.driver.Inject(th, fakesurface.Webhook(e2eHook), "tool wait 60s\nreply never")
	eventually(t, "the second turn", 15*time.Second, func() bool { return len(r.events(t, "tool_started", th)) == 2 })
	close(go_)
	<-pressed
	if started := r.events(t, "turn_started", th); len(started) != 2 || started[0]["turn"] != float64(turn) {
		t.Fatalf("Stop named turn %d; the turns started %v", turn, started)
	}
	r.stillRunning(t, th, 1)
}
