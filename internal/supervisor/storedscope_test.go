package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/runner"
)

func TestStoredScopeHasNoOwnThreadOrForge(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	s.Scopes["c1"] = Scope{ConversationsOnly: true, Conversations: true, Autonomy: Watch, Limits: Limits{Turns: 6, Sends: 5, Tokens: 500000}, RemindersMax: 3}
	beside(t, s.Core, control.Idle, control.Idle, control.Idle)
	if id, err := s.StartOne(ctx, "c1"); id != 0 || !errors.Is(err, ErrNoChat) {
		t.Fatalf("%d %v", id, err)
	}
	s.Start(ctx) // must skip it, including the earlier own thread
	var n int
	s.Core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_dirs`).Scan(&n)
	if n != 0 {
		t.Fatal("own startup chose a directory")
	}
	api := s.API("c1", older)
	if _, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: "start", Repo: "https://example.com/o/listed"}); !errors.Is(err, control.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := api.Forge(ctx, control.ForgeRequest{Repo: "o/listed", Read: control.ForgeReadIssue, Number: 1}); !errors.Is(err, control.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestStoredScopeDropsStaleWakeOnceAcrossReload(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	s.Core.Log = s.Log
	s.Core.Scopes = map[string]core.Scope{"c1": {Enabled: true, Unlisted: true}}
	beside(t, s.Core, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, s.Core, "c1"); err != nil {
		t.Fatal(err)
	}
	exec(t, s.Core, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES (10,'c1','',2,0,'turn_ended','{"by":"caller","outcome":"completion","background":1,"session":3,"turn":7}')`)
	w := &Waker{Core: s.Core, Scope: "c1", Log: s.Log, Clock: at(time.Unix(0, 0).Add(BackgroundWait + time.Hour))}
	r := newWaking(w)
	r.pos = 10
	r.read = 10
	if err := r.loadWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if len(r.stale) != 1 {
		t.Fatalf("stale: %+v", r.stale)
	}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if len(r.stale) != 0 || len(r.waiting) != 0 || !r.empty() {
		t.Fatal("dropped wake stayed pending")
	}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	again := newWaking(w)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := again.loadWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if len(again.stale) != 0 || len(again.waiting) != 0 {
		t.Fatal("dropped wake reloaded")
	}
	if strings.Count(log.String(), "wake dropped") != 1 {
		t.Fatal(log.String())
	}
	var dropped int
	if err := s.Core.Store.DB.QueryRow(`SELECT dropped FROM supervisor_wakes WHERE scope='c1'`).Scan(&dropped); err != nil || dropped != 10 {
		t.Fatalf("%d %v", dropped, err)
	}
}

func TestStoredScopeRestoreDoesNotBindOldOwnThread(t *testing.T) {
	for _, unlisted := range []bool{false, true} {
		t.Run(fmt.Sprintf("unlisted=%v", unlisted), func(t *testing.T) {
			var log bytes.Buffer
			s, tokens := layerSessions(t, &log)
			s.Root = t.TempDir()
			policy := s.Scopes["c1"]
			policy.ConversationsOnly = unlisted
			s.Scopes["c1"] = policy
			beside(t, s.Core, control.Idle, control.Idle, control.Idle)
			for _, thread := range []control.ThreadID{own, older, newer, lookUp} {
				sessionOf(t, s.Core, thread, int64(thread))
				dir := runner.StateDir(s.Root, int64(thread))
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := writeToken(filepath.Join(dir, TokenFile), fmt.Sprintf("%0*d", tokenLen, thread)); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Restore(context.Background()); err != nil {
				t.Fatal(err)
			}
			_, boundOwn := s.issued[own]
			want := 4
			if unlisted {
				want--
			}
			if boundOwn == unlisted || len(tokens.bound) != want {
				t.Fatalf("old own thread token bound=%v, bindings=%d, want own=%v count=%d", boundOwn, len(tokens.bound), !unlisted, want)
			}
			for _, thread := range []control.ThreadID{older, newer, lookUp} {
				if _, ok := s.issued[thread]; !ok {
					t.Fatalf("existing confined conversation/lookup %d lost its token", thread)
				}
			}
			file := filepath.Join(runner.StateDir(s.Root, int64(own)), TokenFile)
			if b, err := os.ReadFile(file); err != nil || string(b) != fmt.Sprintf("%0*d\n", tokenLen, own) {
				t.Fatalf("old own session history was changed: %q %v", b, err)
			}
			if unlisted && strings.Count(log.String(), "own thread of an unlisted scope keeps no tools") != 1 {
				t.Fatalf("missing bounded restore refusal: %s", log.String())
			}
		})
	}
}

// Recovery and resume both ask Confine before launching the agent. Restoring
// a scope must not let a pending or resumed own session regain its tools.
func TestStoredScopeConfineRejectsOldOwnThread(t *testing.T) {
	for _, unlisted := range []bool{false, true} {
		for _, thread := range []control.ThreadID{own, older, lookUp} {
			for _, existingToken := range []bool{false, true} {
				t.Run(fmt.Sprintf("unlisted=%v/thread=%d/token=%v", unlisted, thread, existingToken), func(t *testing.T) {
					var log bytes.Buffer
					s, tokens := layerSessions(t, &log)
					s.Root = t.TempDir()
					policy := s.Scopes["c1"]
					policy.ConversationsOnly = unlisted
					s.Scopes["c1"] = policy
					beside(t, s.Core, control.Asleep, control.Idle, control.Idle)
					sessionOf(t, s.Core, thread, int64(thread))
					state := runner.StateDir(s.Root, int64(thread))
					if err := os.MkdirAll(state, 0700); err != nil {
						t.Fatal(err)
					}
					file := filepath.Join(state, TokenFile)
					if existingToken {
						if err := writeToken(file, testToken); err != nil {
							t.Fatal(err)
						}
					}
					got, err := s.Confine(context.Background(), runner.ConfinedLaunch{Session: int64(thread), Thread: thread, Scope: "c1", StateDir: state, Dir: t.TempDir()})
					if unlisted && thread == own {
						if !errors.Is(err, ErrNoChat) || len(tokens.bound) != 0 || len(got.MCP) != 0 || got.Instructions != "" {
							t.Fatalf("old own launch regained tools: MCP=%d instructions=%v err=%v bindings=%d", len(got.MCP), got.Instructions != "", err, len(tokens.bound))
						}
						b, readErr := os.ReadFile(file)
						if existingToken {
							if readErr != nil || string(b) != testToken+"\n" {
								t.Fatalf("retained token file changed: %q %v", b, readErr)
							}
						} else if !errors.Is(readErr, os.ErrNotExist) {
							t.Fatalf("refused launch created a token: %v", readErr)
						}
					} else if err != nil || len(tokens.bound) != 1 || len(got.MCP) != 1 {
						t.Fatalf("permitted launch lost tools: result=%+v err=%v bindings=%d", got, err, len(tokens.bound))
					}
				})
			}
		}
	}
}

// A stored scope's conversation reader delivers to its live home and drops
// a wake whose home closed, without moving the own reader's cursor.
func TestStoredScopeConversationReaderNeedsLiveHome(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	s.Core.Log = s.Log
	s.Core.Scopes = map[string]core.Scope{"c1": {Enabled: true, Unlisted: true}}
	beside(t, s.Core, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, s.Core, "c1"); err != nil {
		t.Fatal(err)
	}
	w := &Waker{Core: s.Core, Scope: "c1", Log: s.Log, target: older, Clock: at(time.Unix(0, 0))}
	r := newWaking(w)
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	if id, _, err := r.destination(ctx); err != nil || id != older {
		t.Fatalf("live home: %d %v", id, err)
	}
	exec(t, s.Core, `UPDATE threads SET state='closed' WHERE id=1`)
	if _, live, err := r.home(ctx); err != nil || live {
		t.Fatalf("closed home live=%t %v", live, err)
	}
	r.sending = &wake{to: 10, key: fmt.Sprintf("%s~%d", WakeKey(older, 10), older), text: "pending wake"}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if r.sending != nil || strings.Count(log.String(), "wake dropped") != 1 {
		t.Fatal(log.String())
	}
	var dropped int
	if err := s.Core.Store.DB.QueryRow(`SELECT dropped FROM supervisor_wakes WHERE scope='c1'`).Scan(&dropped); err != nil || dropped != 0 {
		t.Fatalf("own cursor moved: %d %v", dropped, err)
	}
}
