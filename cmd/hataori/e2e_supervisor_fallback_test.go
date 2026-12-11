package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// The fake's usage line is sampled on the same clock as the turn events.
func fallbackUsageScript(at time.Time, used int) string {
	age := time.Now().Unix() - at.Add(-time.Second).Unix()
	return fmt.Sprintf("limits %d 86400 week:10080:%d:0", age, used)
}

// A stopped scope already has a timer. Keep moving the supplied clock
// until the newly folded wake is accepted, rather than confusing the stop
// timer with the quiet timer that the worker event is still scheduling.
func (wt *wakeTest) fallbackWake(t *testing.T, owner *wire.Client, thread control.ThreadID, n int) []string {
	t.Helper()
	eventually(t, "fallback wake acceptance", 20*time.Second, func() bool {
		if len(wt.wakes(t, thread)) >= n {
			return true
		}
		wt.clock().advance(30 * time.Second)
		time.Sleep(40 * time.Millisecond)
		return len(wt.wakes(t, thread)) >= n
	})
	return wt.woken(t, owner, thread, n)
}

func TestSupervisorFallbackSwitchesAndReturnsOnReportedReopen(t *testing.T) {
	for _, source := range []string{"own thread", "same-login conversation"} {
		t.Run(source, func(t *testing.T) { checkSupervisorFallbackSwitchAndReopen(t, source == "same-login conversation") })
	}
}

func checkSupervisorFallbackSwitchAndReopen(t *testing.T, conversationLimit bool) {
	t.Helper()
	wt := newWakeTest(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")}, Confines: true}
		cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["fallback"] = map[string]any{"agent": secondAgent, "model": "fallback-model", "effort": "low"}
	})
	sessions := supervisors(t, wt.r.root)
	stop, logged := runDaemonLog(t, wt.r.root)
	owner, err := wire.Dial(wt.r.root)
	if err != nil {
		t.Fatal(err)
	}
	wt.db = wt.r.db(t)
	sv := supervisorReady(t, owner, "c1")
	defer func() {
		if t.Failed() {
			t.Log(logged())
		}
		owner.Close()
		stop()
	}()
	ctx := context.Background()
	var originalSID int64
	var directory, originalResume string
	if err := wt.db.QueryRow(`SELECT s.id,t.workspace,s.agent_session_id FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE t.id=?`, int64(sv.ID)).Scan(&originalSID, &directory, &originalResume); err != nil {
		t.Fatal(err)
	}
	// A different worker of the fallback's trusted local login supplies usage.
	sample := func(key, name string, used int) {
		t.Helper()
		id, err := owner.Start(ctx, control.StartRequest{Key: key, Scope: "c2", Thread: key, Repo: wt.repo, Agent: name, Input: control.Input{Text: fallbackUsageScript(wt.clock().Now(), used) + "\nreply sampled"}})
		if err != nil {
			t.Fatal(err)
		}
		wt.ended(t, id, 1)
	}
	sample("fallback-usage", secondAgent, 40)
	// A separate human conversation still uses the configured main.
	talk, err := sessions.Load().Converse(ctx, supervisor.Call{Scope: "c1", Key: "separate-main", From: people.Join(fakeSurface, e2eOwner), Text: "whoami"})
	if err != nil {
		t.Fatal(err)
	}
	wt.ended(t, talk, 1)
	failureThread := sv.ID
	if conversationLimit {
		failureThread = talk
	}
	sendAndRead(t, owner, failureThread, "main-limit", fallbackUsageScript(wt.clock().Now(), 100)+"\nfail limit")
	wt.read(t, wt.ended(t, failureThread, 2))
	if err := owner.Send(ctx, sv.ID, "held-person", control.Input{Text: "reply held-person-payload"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	var held int
	if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope='c1'`).Scan(&held); err != nil || held != 1 {
		t.Fatalf("held=%d, %v", held, err)
	}
	_, pos := wt.worker(t, owner, "c1", "fallback-trigger", "reply worker-completed")
	wt.read(t, pos)
	wakes := wt.fallbackWake(t, owner, sv.ID, 1)
	if !strings.Contains(wakes[0], "held-person-payload") {
		t.Fatalf("held input missing: %s", wakes[0])
	}
	var nextSID int64
	var name, model, effort, dir, resume string
	load := func() {
		t.Helper()
		if err := wt.db.QueryRow(`SELECT s.id,s.agent,s.model,s.effort,t.workspace,s.agent_session_id FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE t.id=? ORDER BY s.id DESC LIMIT 1`, int64(sv.ID)).Scan(&nextSID, &name, &model, &effort, &dir, &resume); err != nil {
			t.Fatal(err)
		}
	}
	load()
	if nextSID == originalSID || name != secondAgent || model != "fallback-model" || effort != "low" || dir != directory || resume == originalResume {
		t.Fatalf("fallback session: sid=%d name=%s model=%s effort=%s dir=%s resume=%s", nextSID, name, model, effort, dir, resume)
	}
	var active int
	if err := wt.db.QueryRow(`SELECT active FROM supervisor_stops WHERE scope='c1'`).Scan(&active); err != nil || active != 1 {
		t.Fatalf("fallback completion erased the primary stop: active=%d, %v", active, err)
	}
	if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope='c1'`).Scan(&held); err != nil || held != 0 {
		t.Fatalf("held after delivery=%d, %v", held, err)
	}
	fallbackSID := nextSID
	originalThread := sv.ID
	// The daemon reloads the same selected session, without switching or
	// posting its already-receipted notice a second time.
	owner.Close()
	stop()
	stop, owner, sv = wt.start(t)
	if sv.ID != originalThread || sv.Agent != secondAgent {
		t.Fatalf("restart lost fallback: %+v", sv)
	}
	detail, err := owner.Thread(ctx, talk, 0, 0)
	if err != nil || detail.Agent != fake.Name {
		t.Fatalf("fallback changed an existing conversation: %+v, %v", detail, err)
	}
	// An elapsed estimate or fallback completion is not a reopen. A later
	// report from another main-login worker establishes the actual reopen.
	wt.clock().advance(time.Minute)
	sample("main-reopened", fake.Name, 20)
	_, pos = wt.worker(t, owner, "c1", "return-trigger", "reply another-worker-completed")
	wt.read(t, pos)
	wt.fallbackWake(t, owner, sv.ID, 2)
	load()
	if name != fake.Name || nextSID == fallbackSID || dir != directory || resume == originalResume {
		t.Fatalf("main return: sid=%d agent=%s directory=%s resume=%s", nextSID, name, dir, resume)
	}
	eventually(t, "the two transition posts", 10*time.Second, func() bool {
		count := 0
		for _, call := range wt.r.driver.Calls(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}) {
			if call.Op == fakesurface.OpPost && strings.Contains(call.Message.Text, "next wake switched to") {
				count++
			}
		}
		return count == 2
	})
	var notices int
	if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_fallback_notices WHERE scope='c1' AND told=1`).Scan(&notices); err != nil || notices != 2 {
		t.Fatalf("notices=%d, %v", notices, err)
	}
}

func TestSupervisorFallbackAlsoLimitedKeepsPrimaryStopAndHeldInput(t *testing.T) {
	wt := newWakeTest(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")}, Confines: true}
		sv := cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)
		sv["fallback"] = map[string]any{"agent": secondAgent}
		sv["instructions"] = "wake-script"
	})
	stop, owner, sv := wt.start(t)
	defer func() { owner.Close(); stop() }()
	ctx := context.Background()
	id, err := owner.Start(ctx, control.StartRequest{Key: "fallback-sample", Scope: "c2", Thread: "sample", Agent: secondAgent, Repo: wt.repo, Input: control.Input{Text: fallbackUsageScript(wt.clock().Now(), 40)}})
	if err != nil {
		t.Fatal(err)
	}
	wt.ended(t, id, 1)
	sendAndRead(t, owner, sv.ID, "main-limit", fallbackUsageScript(wt.clock().Now(), 100)+"\nfail limit")
	wt.read(t, wt.ended(t, sv.ID, 2))
	var primaryStop int64
	if err := wt.db.QueryRow(`SELECT pos FROM supervisor_stops WHERE scope='c1'`).Scan(&primaryStop); err != nil {
		t.Fatal(err)
	}
	_, pos := wt.worker(t, owner, "c1", "fallback-first", "reply fallback-selected")
	wt.read(t, pos)
	wt.fallbackWake(t, owner, sv.ID, 1)
	// The switch starts with quoted earlier context, not a bare wake script.
	// Fail the next fresh wake explicitly; the fake must not execute a
	// command from that quoted history to establish the fallback's limit.
	_, pos = wt.worker(t, owner, "c1", "fallback-limit", "reply fail limit")
	wt.read(t, pos)
	wt.fallbackWake(t, owner, sv.ID, 2)
	wt.read(t, wt.ended(t, sv.ID, 4))
	var failedAgent, reason string
	if err := wt.db.QueryRow(`SELECT s.agent,json_extract(e.data,'$.reason') FROM events e JOIN sessions s ON s.id=json_extract(e.data,'$.session')
		WHERE e.thread_id=? AND e.kind='turn_ended' ORDER BY e.pos DESC LIMIT 1`, int64(sv.ID)).Scan(&failedAgent, &reason); err != nil || failedAgent != secondAgent || reason != "limit" {
		t.Fatalf("fallback limit was not established: %s %s, %v", failedAgent, reason, err)
	}
	var currentStop int64
	if err := wt.db.QueryRow(`SELECT pos FROM supervisor_stops WHERE scope='c1' AND active=1`).Scan(&currentStop); err != nil || currentStop != primaryStop {
		t.Fatalf("fallback overwrote primary stop: %d -> %d, %v", primaryStop, currentStop, err)
	}
	if err := owner.Send(ctx, sv.ID, "held-after-both-limited", control.Input{Text: "reply retain-this-payload"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	_, pos = wt.worker(t, owner, "c1", "held-worker", "reply more-work")
	wt.read(t, pos)
	wt.quiet(t)
	wt.clock().advance(2 * time.Hour) // elapsed estimates are not reopening evidence
	wt.noTurn(t, sv.ID, 4, "while both providers are limited")
	var held int
	if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope='c1' AND text='reply retain-this-payload'`).Scan(&held); err != nil || held != 1 {
		t.Fatalf("held payload lost: %d, %v", held, err)
	}
	owner.Close()
	stop()
	stop, owner, sv = wt.start(t)
	wt.clock().advance(time.Minute)
	wt.noTurn(t, sv.ID, 4, "after restarting with both providers limited")
}

func TestSupervisorFallbackRequiresLimitAndKnownFallbackAvailability(t *testing.T) {
	wt := newWakeTest(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")}, Confines: true}
		cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["fallback"] = map[string]any{"agent": secondAgent}
	})
	stop, owner, sv := wt.start(t)
	defer func() { owner.Close(); stop() }()
	// A usage report alone is not the reducer's authoritative limit failure.
	sendAndRead(t, owner, sv.ID, "full-report-only", fallbackUsageScript(wt.clock().Now(), 100)+"\nreply still-main")
	wt.read(t, wt.ended(t, sv.ID, 2))
	_, pos := wt.worker(t, owner, "c1", "report-trigger", "reply work")
	wt.read(t, pos)
	wt.fallbackWake(t, owner, sv.ID, 1)
	var name string
	if err := wt.db.QueryRow(`SELECT agent FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, int64(sv.ID)).Scan(&name); err != nil || name != fake.Name {
		t.Fatalf("report alone switched providers: %s, %v", name, err)
	}
	// After a genuine failure, absent fallback evidence must hold the wake.
	sendAndRead(t, owner, sv.ID, "actual-limit", "fail limit")
	wt.read(t, wt.ended(t, sv.ID, 4))
	_, pos = wt.worker(t, owner, "c1", "unknown-fallback", "reply retained")
	wt.read(t, pos)
	wt.quiet(t)
	wt.clock().advance(time.Minute)
	wt.noTurn(t, sv.ID, 4, "without established fallback availability")
	// The stop is held for the fallback: its notice promises no wake at
	// the reset, which would not come without a usage report (#2213).
	want := "The supervisor's agent reached its usage limit. It did not say when its usage window resets, and no wait alone wakes it: " +
		"its next wake waits for a usage report that shows its fallback agent available, or its main agent's usage window reopened."
	var posts []string
	eventually(t, "the notice of the usage limit", 10*time.Second, func() bool {
		posts = wt.limitPosts(sv)
		return len(posts) > 0
	})
	if len(posts) != 1 || !strings.HasPrefix(posts[0], want) {
		t.Fatalf("the posts of the usage limit with a fallback configured: %q, want one that begins %q", posts, want)
	}
}

// A message held during the main agent's limit keeps its outside sources
// (#1909), and when the next wake that carries it runs on the fallback in a
// new conversation, that conversation is marked before its agent reads it.
// It stays marked after the fallback's next own wake restores it. A message
// written in a separate conversation with the supervisor marks only that
// conversation when it is held, so only the wake can mark the fallback's.
// Without sources, nothing is marked.
func TestSupervisorFallbackHeldMessageMarksTheFallbackConversation(t *testing.T) {
	source := control.OutsideText{Kind: "web", ID: "https://example.invalid/held"}
	for _, tc := range []struct {
		name         string
		conversation bool
		outside      []control.OutsideText
	}{
		{"marked, written in a conversation", true, []control.OutsideText{source}},
		{"marked, written in its thread", false, []control.OutsideText{source}},
		{"unmarked, written in a conversation", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			wt := newWakeTest(t, func(cfg map[string]any) {
				cfg["agent"] = fake.Name
				cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")}, Confines: true}
				cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["fallback"] = map[string]any{"agent": secondAgent}
			})
			var running atomic.Pointer[core.Core]
			prev := hooksAt(t, wt.r.root).core
			hooksAt(t, wt.r.root).core = func(c *core.Core) { prev(c); running.Store(c) }
			sessions := supervisors(t, wt.r.root)
			stop, owner, sv := wt.start(t)
			defer func() { owner.Close(); stop() }()
			id, err := owner.Start(ctx, control.StartRequest{Key: "fallback-sample", Scope: "c2", Thread: "sample", Agent: secondAgent, Repo: wt.repo, Input: control.Input{Text: fallbackUsageScript(wt.clock().Now(), 40)}})
			if err != nil {
				t.Fatal(err)
			}
			wt.ended(t, id, 1)
			written := sv.ID
			if tc.conversation {
				talk, err := sessions.Load().Converse(ctx, supervisor.Call{Scope: "c1", Key: "separate", From: people.Join(fakeSurface, e2eOwner), Text: "whoami"})
				if err != nil {
					t.Fatal(err)
				}
				wt.ended(t, talk, 1)
				written = talk
			}
			sendAndRead(t, owner, sv.ID, "main-limit", fallbackUsageScript(wt.clock().Now(), 100)+"\nfail limit")
			wt.read(t, wt.ended(t, sv.ID, 2))

			caller := control.Caller{Principal: "boss", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend}
			if err := running.Load().As(caller).Send(ctx, written, "held", control.Input{Text: "reply held-marked-payload", Outside: tc.outside}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			if n := wt.heldCount(); n != 1 {
				t.Fatalf("%d messages kept during the stop, want 1", n)
			}
			marks := func(what string) {
				t.Helper()
				current, err := store.CurrentMarks(ctx, wt.db, sv.ID)
				if err != nil || !slices.Equal(current, tc.outside) {
					t.Fatalf("%s: the supervisor's conversation is marked by %v (%v), want %v", what, current, err, tc.outside)
				}
				var raw string
				if err := wt.db.QueryRow(`SELECT u.outside FROM turns u JOIN sessions s ON s.id = u.session_id
					WHERE s.thread_id = ? ORDER BY u.id DESC LIMIT 1`, int64(sv.ID)).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var turn []control.OutsideText
				if err := json.Unmarshal([]byte(raw), &turn); err != nil || !slices.Equal(turn, tc.outside) {
					t.Fatalf("%s: the last turn is marked by %s (%v), want %v", what, raw, err, tc.outside)
				}
			}

			_, pos := wt.worker(t, owner, "c1", "fallback-trigger", "reply worker-completed")
			wt.read(t, pos)
			got := wt.fallbackWake(t, owner, sv.ID, 1)
			if !strings.Contains(got[0], "held-marked-payload") {
				t.Fatalf("the fallback wake does not give the held message:\n%s", got[0])
			}
			var agent, key string
			if err := wt.db.QueryRow(`SELECT agent, outside_key FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, int64(sv.ID)).Scan(&agent, &key); err != nil {
				t.Fatal(err)
			}
			if agent != secondAgent || key != "" {
				t.Fatalf("the held message's wake ran on %s in conversation %q, want %s in the thread's", agent, key, secondAgent)
			}
			marks("the fallback's first wake")

			// The fallback's next wake runs in its own conversation and
			// then restores the first one: it keeps its marks.
			_, pos = wt.worker(t, owner, "c1", "fallback-again", "reply more-work")
			wt.read(t, pos)
			wt.fallbackWake(t, owner, sv.ID, 2)
			if err := wt.db.QueryRow(`SELECT agent, outside_key FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, int64(sv.ID)).Scan(&agent, &key); err != nil {
				t.Fatal(err)
			}
			if agent != secondAgent || key != "" {
				t.Fatalf("after the fallback's own wake: %s in conversation %q", agent, key)
			}
			current, err := store.CurrentMarks(ctx, wt.db, sv.ID)
			if err != nil || !slices.Equal(current, tc.outside) {
				t.Fatalf("the restored fallback conversation is marked by %v (%v), want %v", current, err, tc.outside)
			}
		})
	}
}
