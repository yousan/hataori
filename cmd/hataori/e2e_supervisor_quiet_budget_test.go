package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestQuietBudgetCoalescesAcrossMidnightAndRestart(t *testing.T) {
	t.Parallel()
	wt := newWakeTest(t, budget(0, 0, 1000), func(cfg map[string]any) {
		sv := cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)
		sv["quiet_hours_share"] = 0.25
		sv["quiet_hours"] = map[string]any{"from": "23:00", "to": "08:00"}
	})
	stop, owner, sv := wt.start(t)
	// Start late enough that every real invocation reaches a future night.
	night := time.Date(wakeBase.Year(), wakeBase.Month(), wakeBase.Day()+1, 23, 0, 0, 0, time.Local)
	wt.until(t, night)
	sendAndRead(t, owner, sv.ID, "below", "usage 249 0 0 0 0 0\nreply below share")
	_, pos := wt.worker(t, owner, "c1", "before", "reply before limit")
	wt.read(t, pos)
	wt.quiet(t)
	wt.woken(t, owner, sv.ID, 1)
	sendAndRead(t, owner, sv.ID, "at", "usage 1 0 0 0 0 0\nreply reached share")
	a, pos := wt.worker(t, owner, "c1", "a", "reply alpha")
	wt.held(t, pos)
	if wt.handled(t) >= pos {
		t.Fatal("held completion was consumed")
	}
	got := wt.noticed(t, sv, 1)
	if !strings.Contains(got[0], "quiet-hours share 0.25") || strings.Contains(got[0], "except for") {
		t.Fatalf("quiet notice: %s", got[0])
	}
	// A direct person turn runs now even though automatic wakes are held.
	if reply := sendAndRead(t, owner, sv.ID, "person", "reply immediate person answer"); reply != "immediate person answer" {
		t.Fatalf("person turn: %q", reply)
	}
	b, pos := wt.worker(t, owner, "c1", "b", "reply beta")
	wt.held(t, pos)
	if len(wt.wakes(t, sv.ID)) != 1 {
		t.Fatal("woken during quiet hold")
	}
	stop()
	// The current day's count is now zero. The reached hold and its event
	// cursor must still survive the restart, including the second completion.
	wt.until(t, night.Add(2*time.Hour))
	stop, owner, _ = wt.start(t)
	defer stop()
	wt.held(t, pos)
	wt.noticed(t, sv, 1)
	if len(wt.wakes(t, sv.ID)) != 1 {
		t.Fatal("midnight restart bypassed hold")
	}
	c, pos := wt.worker(t, owner, "c1", "c", "reply gamma")
	wt.held(t, pos)
	end := time.Date(night.Year(), night.Month(), night.Day()+1, 8, 0, 0, 0, time.Local)
	wt.until(t, end.Add(-time.Second))
	if len(wt.wakes(t, sv.ID)) != 1 {
		t.Fatal("woken before quiet end")
	}
	wt.until(t, end)
	got = wt.woken(t, owner, sv.ID, 2)
	for _, id := range []control.ThreadID{a, b, c} {
		if !strings.Contains(got[1], fmt.Sprintf("\nThread %d:", id)) {
			t.Fatalf("held thread %d missing:\n%s", id, got[1])
		}
	}
	wt.hour()
	if len(wt.wakes(t, sv.ID)) != 2 {
		t.Fatal("duplicate wake after quiet end")
	}
	// Outside quiet hours, the share does not replace the ordinary daily cap.
	sendAndRead(t, owner, sv.ID, "day", "usage 999 0 0 0 0 0\nreply daytime")
	_, pos = wt.worker(t, owner, "c1", "day-worker", "reply day")
	wt.read(t, pos)
	wt.quiet(t)
	wt.woken(t, owner, sv.ID, 3)
	sendAndRead(t, owner, sv.ID, "day-cap", "usage 1 0 0 0 0 0\nreply capped")
	_, pos = wt.worker(t, owner, "c1", "capped-worker", "reply held by daily cap")
	wt.held(t, pos)
	if len(wt.wakes(t, sv.ID)) != 3 {
		t.Fatal("daily cap bypassed outside quiet hours")
	}
}

// A wake saved before quiet hours is still pending evidence. Recover it
// without a bypass or duplicate, including a crash after Send accepted it.
func TestQuietBudgetStoredWakeRecovery(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"stored", "sent"} {
		t.Run(step, func(t *testing.T) {
			wt := newWakeTest(t, budget(0, 0, 1000), func(cfg map[string]any) {
				sv := cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)
				sv["quiet_hours_share"] = 0.25
				sv["quiet_hours"] = map[string]any{"from": "23:00", "to": "08:00"}
			})
			h := func(at string) error {
				if at == step {
					return fmt.Errorf("stop at %s", step)
				}
				return nil
			}
			wt.hook.Store(&h)
			stop, owner, sv := wt.start(t)
			night := time.Date(wakeBase.Year(), wakeBase.Month(), wakeBase.Day()+1, 23, 0, 0, 0, time.Local)
			wt.until(t, night.Add(-time.Minute))
			sendAndRead(t, owner, sv.ID, "usage", "usage 250 0 0 0 0 0\nreply spent")
			a, pos := wt.worker(t, owner, "c1", "a", "reply alpha")
			wt.read(t, pos)
			wt.quiet(t)
			var savedKey, savedText string
			eventually(t, "stored wake", 10*time.Second, func() bool {
				return wt.db.QueryRow(`SELECT send_key,send_text FROM supervisor_wakes WHERE scope='c1'`).Scan(&savedKey, &savedText) == nil && savedKey != ""
			})
			if step == "sent" {
				wt.woken(t, owner, sv.ID, 1)
			}
			stop()
			wt.until(t, night)
			stop, owner, _ = wt.start(t)
			defer stop()
			if step == "stored" {
				eventually(t, "recovered quiet hold", 10*time.Second, func() bool {
					var until int64
					return wt.db.QueryRow(`SELECT until FROM supervisor_quiet_budget_holds WHERE scope='c1'`).Scan(&until) == nil
				})
				if len(wt.wakes(t, sv.ID)) != 0 {
					t.Fatal("stored wake bypassed quiet budget")
				}
				var key, text string
				if err := wt.db.QueryRow(`SELECT send_key,send_text FROM supervisor_wakes WHERE scope='c1'`).Scan(&key, &text); err != nil || key != savedKey || text != savedText {
					t.Fatalf("pending evidence changed: %q %v", key, err)
				}
				eventually(t, "recovered hold timer", 10*time.Second, func() bool { return wt.clock().waiting() > 0 })
				wt.until(t, time.Date(night.Year(), night.Month(), night.Day()+1, 8, 0, 0, 0, time.Local))
			}
			got := wt.woken(t, owner, sv.ID, 1)
			if !strings.Contains(got[0], fmt.Sprintf("\nThread %d:", a)) {
				t.Fatalf("stored completion lost: %s", got[0])
			}
			eventually(t, "receipt committed", 10*time.Second, func() bool { return wt.handled(t) >= pos })
			if len(wt.wakes(t, sv.ID)) != 1 {
				t.Fatal("accepted wake repeated")
			}
		})
	}
}

// The daily cap can hold a wake before quiet hours start. No gate admission
// occurs at the quiet boundary: midnight must reconstruct the reached share
// from usage evidence, rather than admitting against the new day's zero count.
func TestQuietBudgetDailyHoldBeforeQuietStart(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart_%t", restart), func(t *testing.T) {
			wt := newWakeTest(t, budget(0, 0, 1000), func(cfg map[string]any) {
				sv := cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)
				sv["quiet_hours_share"] = 0.25
				sv["quiet_hours"] = map[string]any{"from": "23:00", "to": "08:00"}
			})
			stop, owner, sv := wt.start(t)
			defer func() { stop() }()
			night := time.Date(wakeBase.Year(), wakeBase.Month(), wakeBase.Day()+1, 23, 0, 0, 0, time.Local)
			wt.until(t, night.Add(-time.Hour))
			sendAndRead(t, owner, sv.ID, "spent", "usage 1000 0 0 0 0 0\nreply daily cap")
			a, pos := wt.worker(t, owner, "c1", "a", "reply alpha")
			wt.held(t, pos)
			wt.noticed(t, sv, 1)
			wt.until(t, night)
			eventually(t, "daily hold timer at quiet start", 10*time.Second, func() bool { return wt.clock().waiting() == 1 })
			var holds int
			if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_quiet_budget_holds WHERE scope='c1'`).Scan(&holds); err != nil || holds != 0 {
				t.Fatalf("expected no pre-midnight quiet admission: %d holds, %v", holds, err)
			}
			if restart {
				stop()
			}
			midnight := time.Date(night.Year(), night.Month(), night.Day()+1, 0, 0, 0, 0, time.Local)
			wt.until(t, midnight)
			if restart {
				stop, owner, _ = wt.start(t)
				wt.read(t, pos)
				wt.quiet(t)
			}
			eventually(t, "midnight budget decision", 10*time.Second, func() bool {
				return len(wt.wakes(t, sv.ID)) > 0 || len(wt.notices(sv)) >= 2
			})
			if got := wt.wakes(t, sv.ID); len(got) != 0 {
				t.Fatalf("midnight reset released the daily-held wake during quiet hours: %q", got)
			}
			end := time.Date(night.Year(), night.Month(), night.Day()+1, 8, 0, 0, 0, time.Local)
			var heldUntil int64
			if err := wt.db.QueryRow(`SELECT until FROM supervisor_quiet_budget_holds WHERE scope='c1'`).Scan(&heldUntil); err != nil || heldUntil != end.UnixMilli() {
				t.Fatalf("reconstructed hold ends at %d, %v; want %v", heldUntil, err, end)
			}
			if wt.handled(t) >= pos {
				t.Fatal("held completion was consumed")
			}
			if reply := sendAndRead(t, owner, sv.ID, "person", "reply immediate"); reply != "immediate" {
				t.Fatalf("person turn: %q", reply)
			}
			b, pos := wt.worker(t, owner, "c1", "b", "reply beta")
			wt.held(t, pos)
			wt.until(t, end)
			got := wt.woken(t, owner, sv.ID, 1)
			for _, id := range []control.ThreadID{a, b} {
				if !strings.Contains(got[0], fmt.Sprintf("\nThread %d:", id)) {
					t.Fatalf("thread %d lost from aggregate: %s", id, got[0])
				}
			}
			eventually(t, "aggregate receipt committed", 10*time.Second, func() bool { return wt.handled(t) >= pos })
			if len(wt.wakes(t, sv.ID)) != 1 {
				t.Fatal("duplicate aggregate")
			}
		})
	}
}
