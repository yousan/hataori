package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/workspace"
)

// Scripted model choices prove the causal reminder path, not model judgement:
// the same recorded hold without set_reminder must not schedule a wake.
func TestSupervisorHoldRecheckReminder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reminder bool
	}{
		{"scheduled", true},
		{"record_alone_does_not_wake", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wt := newWakeTest(t, budget(0, 0, 0), func(cfg map[string]any) {
				cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["instructions"] = "wake-script"
			})
			stop, owner, sv := wt.start(t)
			defer stop()
			set := wt.clock().Now()
			due := set.Add(time.Hour)
			hold := "Hold worker dispatch; lift only on the person's explicit answer; re-check " + due.Format(time.RFC3339)
			recheck := "Re-check the person's answer; keep the hold if absent, elapsed time is not approval"
			// The fake supervisor records its hold and uses its real MCP tool.
			// The test never inserts a reminder or synthesizes a wake itself.
			script := toolScript(t, supervisor.ToolWork, map[string]any{
				"op": "write", "record": supervisor.WorkRecord{
					Schema: 1, Objective: "Re-check dispatch hold", Completion: "Person explicitly releases the hold",
					SourceThread: sv.ID, ReportThread: sv.ID, State: "waiting", Wait: hold,
					Next: "Read the person's answer at " + due.Format(time.RFC3339) + "; reminder unconfirmed",
				},
			})
			if tc.reminder {
				script += "\n" + toolScript(t, supervisor.ToolRemind, map[string]any{"minutes": 60, "note": "reply " + recheck})
			}
			script += "\nreply " + hold
			if got := sendAndRead(t, owner, sv.ID, "place-hold", script); got != hold {
				t.Fatalf("hold message: %q, want %q", got, hold)
			}
			stored, err := os.ReadFile(filepath.Join(workspace.ScopePath(wt.r.root, "c1"), supervisor.WorkPath))
			var record supervisor.WorkRecord
			if err != nil || json.Unmarshal(stored, &record) != nil || record.Wait != hold {
				t.Fatalf("hold was not actually recorded: %s, %v", stored, err)
			}
			conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}
			wt.r.posted(t, conv, hold)
			wt.noWake(t, sv.ID, 59*time.Minute, 0, "before the re-check")
			if !tc.reminder {
				wt.noWake(t, sv.ID, 2*time.Minute, 0, "after the re-check with only a stored hold")
				return
			}
			wt.steps(time.Minute)
			wake := wt.woken(t, owner, sv.ID, 1)[0]
			want := "hataori: 1 reminder of yours came due.\n\nReminder 1, due " + due.Format("2006-01-02 15:04 MST")
			if !strings.HasPrefix(wake, want) || !strings.Contains(wake, "> reply "+recheck+"\n") ||
				!strings.Contains(wake, hold) {
				t.Fatalf("reminder wake did not recover the hold and re-check: %s", wake)
			}
			var key string
			if err := wt.db.QueryRow(`SELECT json_extract(data, '$.key') FROM events WHERE thread_id = ? AND kind = 'turn_started' ORDER BY pos DESC LIMIT 1`,
				int64(sv.ID)).Scan(&key); err != nil {
				t.Fatal(err)
			}
			if ids := supervisor.WakeReminders(key); len(ids) != 1 || ids[0] != 1 {
				t.Fatalf("wake %q is not caused by reminder 1: %v", key, ids)
			}
			wt.r.posted(t, conv, recheck)
			wt.noWake(t, sv.ID, time.Hour, 1, fmt.Sprintf("after one-shot reminder at %s", due))
		})
	}
}
