package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// Exercise each bypass independently: a failure in the worker path must not
// hide a human-message or conversation-origin regression (#1817).
func TestConversationUsageLimit(t *testing.T) {
	for _, scenario := range []string{"worker home", "human files", "conversation origin"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSvTalks(t, "act", budget(0, 0, 0))
			wt := f.wt
			talk := f.talk(t, "limited")
			origin := f.sv.ID
			if scenario == "conversation origin" {
				origin = talk
			}
			sendAndRead(t, f.owner, origin, "limit", "fail limit")
			wt.read(t, wt.ended(t, origin, 2))
			end := wt.stopEnd(t)
			turns := wt.turns(t, talk)
			if scenario == "worker home" {
				api, err := wire.DialToken(wt.r.root, tokenOf(t, wt.r.root, talk))
				if err != nil {
					t.Fatal(err)
				}
				defer api.Close()
				worker, err := api.Start(context.Background(), control.StartRequest{Scope: "c1", Key: "limited-worker", Repo: wt.repo, Input: control.Input{Text: "reply retained-home-result"}})
				if err != nil {
					t.Fatal(err)
				}
				wt.read(t, wt.ended(t, worker, 1))
				// The scope reader's stop timer can exist before the home's
				// quiet timer. Advance bounded steps so both readers run.
				for range 10 {
					wt.clock().advance(30 * time.Second)
					time.Sleep(100 * time.Millisecond)
				}
				wt.noTurn(t, talk, turns, "while its scope is stopped")
				f.restart(t)
				wt.noTurn(t, talk, turns, "after restarting during the stop")
				wt.until(t, end)
				// If the home timer runs first at the deadline, it waits for
				// the scope owner to commit release and refreshes one tick later.
				wt.settle(t, "home to observe the scope stop ending", func() bool { return len(wt.wakes(t, talk)) == 1 })
				got := wt.woken(t, f.owner, talk, 1)
				if strings.Count(got[0], "> retained-home-result") != 1 {
					t.Fatalf("home wake lost or repeated its worker: %q", got)
				}
				wt.clock().advance(2 * time.Hour)
				wt.noTurn(t, talk, turns+1, "after replay")
				return
			}
			wt.r.driver.InjectWith(f.chat("limited"), fakesurface.Person(svCaller), "reply held conversation message", func(in *surface.Inbound) {
				in.Call = true
				in.Files = []surface.File{{Name: "conversation.txt", URL: "https://cdn.example.invalid/input"}}
			})
			eventually(t, "conversation input to be held or incorrectly start", 10*time.Second, func() bool {
				return wt.heldCount() == 1 || wt.turns(t, talk) != turns
			})
			wt.noTurn(t, talk, turns, "after human input during the stop")
			var text string
			if err := wt.db.QueryRow(`SELECT text FROM supervisor_held WHERE scope = 'c1' AND thread = ?`, talk).Scan(&text); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(text, `Attachment "conversation.txt" skipped: `) {
				t.Fatalf("held input lost its file line: %q", text)
			}
			info, err := f.owner.Thread(context.Background(), origin, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if posts := wt.limitPosts(info.ThreadInfo); len(posts) != 1 || !strings.HasPrefix(posts[0], "The supervisor's agent reached its usage limit.") {
				t.Fatalf("want exactly one stop notice, no chat failure: %q", posts)
			}
			// The conversation is told why its message waits, also when the
			// stop came from the own thread, once (#2019).
			talkInfo, err := f.owner.Thread(context.Background(), talk, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			wt.clock().advance(time.Minute)
			eventually(t, "the conversation's stop notice", 10*time.Second, func() bool { return len(wt.limitPosts(talkInfo.ThreadInfo)) > 0 })
			if posts := wt.limitPosts(talkInfo.ThreadInfo); len(posts) != 1 || !strings.HasPrefix(posts[0], "The supervisor's agent reached its usage limit.") {
				t.Fatalf("want exactly one stop notice in the conversation: %q", posts)
			}
			f.restart(t)
			ownTurns, ownWakes := wt.turns(t, f.sv.ID), len(wt.wakes(t, f.sv.ID))
			posted := len(wt.posts(f.chat("limited")))
			wt.until(t, end)
			// Woken into the conversation where it was written, not the own
			// thread (#2019); the home reader may see the stop's end a tick
			// after its owner.
			wt.settle(t, "the conversation's wake with the held message", func() bool { return len(wt.wakes(t, talk)) == 1 })
			got := wt.woken(t, f.owner, talk, 1)
			if strings.Count(got[0], "> reply held conversation message") != 1 || !strings.Contains(got[0], `Attachment "conversation.txt" skipped: `) {
				t.Fatalf("replay lost or duplicated held input/files: %q", got)
			}
			eventually(t, "the conversation's answer in its chat thread", 10*time.Second, func() bool { return len(wt.posts(f.chat("limited"))) > posted })
			eventually(t, "held input consumed", 10*time.Second, func() bool { return wt.heldCount() == 0 })
			for _, w := range wt.wakes(t, f.sv.ID) {
				if strings.Contains(w, "held conversation message") {
					t.Fatalf("the own thread was given the conversation's message: %q", w)
				}
			}
			if n := wt.turns(t, f.sv.ID); n != ownTurns || len(wt.wakes(t, f.sv.ID)) != ownWakes {
				t.Fatalf("the own thread took %d turns, %d wakes for the conversation's message, want %d, %d", n, len(wt.wakes(t, f.sv.ID)), ownTurns, ownWakes)
			}
			f.restart(t)
			wt.clock().advance(2 * time.Hour)
			wt.noTurn(t, talk, wt.turns(t, talk), "after held replay and restart")
			if got := wt.wakes(t, talk); len(got) != 1 {
				t.Fatalf("held input replayed more than once: %q", got)
			}
			if posts := wt.limitPosts(info.ThreadInfo); len(posts) != 1 {
				t.Fatalf("notice repeated across restart: %q", posts)
			}
			if posts := wt.limitPosts(talkInfo.ThreadInfo); len(posts) != 1 {
				t.Fatalf("conversation notice repeated across restart: %q", posts)
			}
		})
	}
}

// A person's call that starts a conversation during the stop launches no
// agent either: the first wake after the stop gives it, naming the new
// conversation, and its next message then starts its agent (#2034).
func TestConversationStartDuringUsageLimit(t *testing.T) {
	f := newSvTalks(t, "act", budget(0, 0, 0))
	wt := f.wt
	sendAndRead(t, f.owner, f.sv.ID, "limit", "fail limit")
	wt.read(t, wt.ended(t, f.sv.ID, 2))
	end := wt.stopEnd(t)
	person := people.Join(fakeSurface, svCaller)
	talk, err := f.as(person, "held-start", "reply held first call")
	if err != nil || talk == 0 {
		t.Fatalf("call during the stop: %d, %v", talk, err)
	}
	eventually(t, "the call to be held", 10*time.Second, func() bool { return wt.heldCount() == 1 })
	wt.noTurn(t, talk, 0, "after a call during the stop")
	var thread int64
	if err := wt.db.QueryRow(`SELECT thread FROM supervisor_held WHERE scope = 'c1'`).Scan(&thread); err != nil || control.ThreadID(thread) != talk {
		t.Fatalf("held for thread %d, %v; want %d", thread, err, talk)
	}
	f.restart(t)
	wt.noTurn(t, talk, 0, "after restarting during the stop")
	wt.until(t, end)
	got := wt.woken(t, f.owner, f.sv.ID, 1)
	if strings.Count(got[0], "> reply held first call") != 1 || !strings.Contains(got[0], fmt.Sprintf("Thread %d, by ", talk)) {
		t.Fatalf("first wake lost or misplaced the held call: %q", got)
	}
	eventually(t, "held call consumed", 10*time.Second, func() bool { return wt.heldCount() == 0 })
	wt.noTurn(t, talk, 0, "after the wake")
	wt.r.driver.InjectWith(f.chat("held-start"), fakesurface.Person(svCaller), "reply after the stop", func(in *surface.Inbound) { in.Call = true })
	wt.ended(t, talk, 1)
}

func TestConversationWithoutUsageLimitStillAcceptsWork(t *testing.T) {
	f := newSvTalks(t, "act", budget(0, 0, 0))
	talk := f.talk(t, "unlimited")
	api, err := wire.DialToken(f.wt.r.root, tokenOf(t, f.wt.r.root, talk))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	worker, err := api.Start(context.Background(), control.StartRequest{Scope: "c1", Key: "unlimited-worker", Repo: f.wt.repo, Input: control.Input{Text: "reply live-home-result"}})
	if err != nil {
		t.Fatal(err)
	}
	f.wt.ended(t, worker, 1)
	f.wt.settle(t, "home wake without a usage stop", func() bool { return len(f.wt.wakes(t, talk)) == 1 })
	f.wt.woken(t, f.owner, talk, 1)
	f.wt.r.driver.InjectWith(f.chat("unlimited"), fakesurface.Person(svCaller), "reply immediate human input", func(in *surface.Inbound) { in.Call = true })
	f.wt.ended(t, talk, 3)
	if f.wt.heldCount() != 0 {
		t.Fatal("human input was held without a usage stop")
	}
}

// posts returns what was posted in the chat thread conv.
func (wt *wakeTest) posts(conv surface.Conversation) []string {
	var out []string
	for _, c := range wt.r.driver.Calls(conv) {
		if c.Op == fakesurface.OpPost {
			out = append(out, c.Message.Text)
		}
	}
	return out
}
