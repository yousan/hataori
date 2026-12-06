package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// Run in CI: these cases start the complete daemon with a fake surface and
// fake agent. The focused internal/chat tests exercise routing without hosts.
func TestDaemonChannelWorkerCalls(t *testing.T) {
	t.Parallel()
	repo, other := bareRepo(t), bareRepo(t)
	for _, tc := range []struct {
		name, calls, repo, override string
		worker                      bool
	}{
		{"worker", "worker", repo, "", true},
		{"default worker", "", repo, "", true},
		{"override", "worker", repo, other, true},
		{"conversation", "conversation", repo, "", false},
		{"legacy", "", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := svRoot(t, true, func(cfg map[string]any) {
				sc := cfg["scopes"].([]map[string]any)[0]
				if tc.calls != "" {
					sc["calls"] = tc.calls
				}
				if tc.repo != "" {
					sc["repo"] = tc.repo
				}
				sc["model"] = "worker-model"
			})
			r.deadline = time.Now().Add(time.Minute)
			startDaemon(t, r.root)
			r.connected(t)
			api, err := wire.Dial(r.root)
			if err != nil {
				t.Fatal(err)
			}
			defer api.Close()
			sv := supervisorThread(t, api, "c1", control.Idle)
			call := func(conv surface.Conversation, from, text string) surface.Inbound {
				return r.driver.InjectWith(conv, fakesurface.Person(from), "<@self> "+text, func(in *surface.Inbound) { in.Call = true; in.OwnMentions = []surface.Span{{Start: 0, End: 8}} })
			}
			// A guest's call starts nothing and retains the ordinary refusal log.
			call(c1, "guest", "reply forbidden")
			ts, err := api.Threads(context.Background(), control.Filter{})
			if err != nil || len(ts) != 1 {
				t.Fatalf("guest created threads: %+v, %v", ts, err)
			}
			text := "reply channel answer"
			wantRepo := tc.repo
			if tc.override != "" {
				text = "repo:" + tc.override + " " + text
				wantRepo = tc.override
			}
			in := call(c1, e2eOwner, text)
			conv := r.thread(t, 1)
			r.posted(t, conv, "channel answer")
			id, err := strconv.ParseInt(numberOf(t, r.root, conv), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			info, err := api.Thread(context.Background(), control.ThreadID(id), 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.worker {
				if info.Kind != control.KindOrdinary || info.Repo != wantRepo || info.Agent != sv.Agent || info.Model != "worker-model" {
					t.Fatalf("worker: %+v", info)
				}
				if b, err := os.ReadFile(filepath.Join(r.root, "workspaces", strconv.FormatInt(id, 10), "README")); err != nil || string(b) != "hello\n" {
					t.Fatalf("clone: %q, %v", b, err)
				}
			} else if info.Kind != control.KindConversation || info.Repo != "" {
				t.Fatalf("conversation: %+v", info)
			} else {
				postedAtOnce(t, r, "channel answer")
			}
			found := false
			for _, c := range r.driver.Calls(c1) {
				if c.Op == fakesurface.OpOpenThread && c.Opened == conv {
					found = true
					if c.From != in.Ref.ID {
						t.Fatal("thread did not open on calling message")
					}
				}
			}
			if !found {
				t.Fatal("no thread was opened on the call")
			}
			// Linked workers keep the mention in their input, as before.
			// Put the fake agent's command on its own line so that it is
			// executable both with that mention and in a conversation.
			call(conv, e2eOwner, "\nreply follow-up")
			r.posted(t, conv, "follow-up")
			// Under either setting an existing unlinked chat thread is a conversation.
			existing := surface.Conversation{Channel: "c1", Thread: "existing"}
			call(existing, e2eOwner, "reply existing answer")
			r.posted(t, existing, "existing answer")
			postedAtOnce(t, r, "existing answer")
			existingID, _ := strconv.ParseInt(numberOf(t, r.root, existing), 10, 64)
			info, err = api.Thread(context.Background(), control.ThreadID(existingID), 0, 0)
			if err != nil || info.Kind != control.KindConversation {
				t.Fatalf("existing: %+v, %v", info, err)
			}
			call(existing, e2eOwner, "reply continued")
			r.posted(t, existing, "continued")
		})
	}
}

// postedAtOnce fails unless the posted row with text took no retry. A
// conversation's answer has no prompt to reply to, and waiting for one
// held it back for two of the outbox's retry ticks (#1671). The row is
// marked sent only after the post, so it waits for that first; a failed
// post is counted before the post that goes through.
func postedAtOnce(t *testing.T, r *chatRoot, text string) {
	t.Helper()
	var state string
	var failures int
	eventually(t, "the row of "+text+" marked sent", 15*time.Second, func() bool {
		if err := r.db(t).QueryRow(`SELECT state, failures FROM chat_outbox WHERE json_extract(message, '$.text') = ?`, text).Scan(&state, &failures); err != nil {
			t.Fatalf("the row of %q: %v", text, err)
		}
		return state == "sent"
	})
	if failures != 0 {
		t.Fatalf("the row of %q was sent after %d failed posts, want sent at once", text, failures)
	}
}

func TestDaemonRefusesInvalidCallRepository(t *testing.T) {
	t.Parallel()
	r := newChatRoot(t, func(cfg map[string]any) { cfg["scopes"].([]map[string]any)[0]["repo"] = "-invalid" })
	err := daemon(context.Background(), r.root, &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "scopes[0].repo") || strings.ContainsAny(err.Error(), "\n\r") {
		t.Fatalf("startup: %v", err)
	}
	if r.driver.Connected() {
		t.Fatal("connected with a refused repository")
	}
}
