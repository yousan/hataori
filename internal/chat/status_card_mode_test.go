package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func TestStatusCardUsesSourceProgressModeForEveryLink(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    activity.Mode
		legacy  map[string]bool
		details bool
	}{
		{name: "off", mode: activity.Off},
		{name: "legacy-off", legacy: map[string]bool{channel: false}},
		{name: "invalid-fails-closed", mode: "invalid"},
		{name: "explicit-off-overrides-legacy", mode: activity.Off, legacy: map[string]bool{channel: true}},
		{name: "final-only", mode: activity.FinalOnly, details: true},
		{name: "streaming-overrides-legacy", mode: activity.Streaming, legacy: map[string]bool{channel: false}, details: true},
		{name: "default", details: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const linkedChannel = "c9"
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.ShowIn = map[string][]string{linkedChannel: {channel}}
				// The destination's policy differs deliberately: the source
				// scope governs its activity in all authorized links.
				linkedMode := activity.Streaming
				if tc.details {
					linkedMode = activity.Off
				}
				fe.ProgressLogModes = map[string]activity.Mode{linkedChannel: linkedMode}
				if tc.mode != "" {
					fe.ProgressLogModes[channel] = tc.mode
				}
				fe.ProgressLogs = tc.legacy
			})
			id := f.runningThread(t)
			own, linked := f.conv(id), f.shownIn(t, id, linkedChannel)
			const plan = "- [~] Inspect private-plan.txt"
			f.event(t, id, "plan_updated", map[string]any{"text": plan})
			for _, tool := range []struct{ name, summary string }{
				{"Bash", "Bash: mysql -pSECRET"},
				{"Bash", "Bash: sshpass -pSECRET"},
				{"Read", "Read: private/settings.txt"},
			} {
				f.event(t, id, "tool_started", map[string]any{"id": tool.summary, "tool": tool.name, "summary": tool.summary})
				// Replay stored, scoped events just as a fresh reader does.
				r := &reader{quiet: map[control.ThreadID]*quiet{}, conv: f.conv}
				events, err := f.fe.Outbox.Store.Events(context.Background(), control.Filter{Thread: id}, 0, 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range events {
					r.track(e)
				}
				q := r.quiet[id]
				now := q.since.Add(10 * time.Second)
				// Initial rows fan out; timer rows render for each link.
				initial := everyLink(f.fe.lineRows(context.Background(), r, now, id, q), []surface.Conversation{own, linked})
				for _, rows := range [][]Row{initial, f.fe.tick(context.Background(), r, now)} {
					if len(rows) != 2 || rows[0].Conv != own || rows[1].Conv != linked {
						t.Fatalf("expected both authorized links: %+v", rows)
					}
					for _, row := range rows {
						m := row.Message
						if !m.Quiet || len(m.Notify) != 0 || len(m.Choices) != 1 || m.Choices[0] != stopChoice(id, q.turn) {
							t.Fatalf("card changed Stop binding or notifications: %+v", m)
						}
						if tc.details {
							if !strings.Contains(m.Text, "Plan:\n"+plan) || !strings.Contains(m.Text, "Now: "+tool.summary+" · ") {
								t.Fatalf("enabled details lost: %q", m.Text)
							}
						} else {
							if !strings.HasPrefix(m.Text, "Now: "+tool.name+" · ") {
								t.Errorf("off card must show only the tool name: %q", m.Text)
							}
							for _, detail := range []string{"Plan:", "private-plan", "mysql", "sshpass", "SECRET", "private/settings"} {
								if strings.Contains(m.Text, detail) {
									t.Errorf("off card disclosed %q: %q", detail, m.Text)
								}
							}
						}
					}
				}
			}
		})
	}
}
