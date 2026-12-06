package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/wire"
)

// The fake exits after the assessment's durable MCP write, before rendering
// any final answer. Only an already accepted reminder supplies the later wake.
func TestSupervisorWorkReportInterruptedBeforeRendering(t *testing.T) {
	t.Parallel()
	testWorkReportInterruption(t, 0)
}

func TestSupervisorWorkReportRetainsBudgetWait(t *testing.T) {
	t.Parallel()
	testWorkReportInterruption(t, 1)
}

func testWorkReportInterruption(t *testing.T, turns int) {
	t.Helper()
	wt := newWakeTest(t, budget(turns, 0, 0), func(cfg map[string]any) {
		cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["instructions"] = "wake-script"
	})
	stop, owner, sv := wt.start(t)
	defer func() { stop() }()
	ctx := context.Background()
	connect := func() *wire.Client {
		t.Helper()
		c, err := wire.DialToken(wt.r.root, tokenOf(t, wt.r.root, sv.ID))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	api := connect()
	remindIn(t, api, 10*time.Minute, "reply recovered work report")
	r := supervisor.WorkRecord{Schema: 1, Objective: "Answer the accepted request", Completion: "Two attributed sources",
		SourceThread: sv.ID, ReportThread: sv.ID, State: "complete", Next: "Report the assessed answer", Evidence: "fake assessment"}
	b, _ := json.Marshal(map[string]any{"op": "write", "record": r})
	if err := owner.Send(ctx, sv.ID, "assess-before-exit", control.Input{Text: "mcp work_record " + string(b) + "\nexit"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	eventually(t, "assessment durable before rendering", 15*time.Second, func() bool {
		ans, err := api.Files(ctx, control.FilesRequest{Op: control.FilesRead, Path: supervisor.WorkPath})
		return err == nil && ans.File != nil && strings.Contains(ans.File.Text, `"state": "complete"`)
	})
	wt.ended(t, sv.ID, 2)
	var finals int
	if err := wt.db.QueryRow(`SELECT count(*) FROM events WHERE thread_id = ? AND kind = 'text'
		AND json_extract(data, '$.final') = 1 AND pos > (SELECT pos FROM events WHERE thread_id = ?
		AND kind = 'turn_started' AND json_extract(data, '$.key') = 'assess-before-exit')`, sv.ID, sv.ID).Scan(&finals); err != nil || finals != 0 {
		t.Fatalf("interruption boundary: finals=%d, err=%v", finals, err)
	}
	stop()
	wt.clock().advance(11 * time.Minute)
	stop, owner, _ = wt.start(t)
	if turns > 0 {
		wt.noticed(t, sv, 1)
		if got := wt.wakes(t, sv.ID); len(got) != 0 {
			t.Fatalf("budget bypass: %v", got)
		}
		stored, err := os.ReadFile(filepath.Join(threadDir(t, wt.r.root, sv.ID), supervisor.WorkPath))
		if err != nil || !strings.Contains(string(stored), `"state": "complete"`) {
			t.Fatalf("budget wait lost assessment: %s %v", stored, err)
		}
		wt.until(t, wakeBase.Add(time.Hour+time.Minute))
	}
	wake := wt.wokenN(t, owner, sv.ID, 1)[0]
	if !strings.Contains(wake, "Pending work report") || !strings.Contains(wake, `"state":"complete"`) {
		t.Fatalf("pending report lost across restart: %s", wake)
	}
	conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}
	wt.r.posted(t, conv, "recovered work report")
	// Wait for the ordinary outbox receipt before another supported restart.
	eventually(t, "ordinary report receipt", 10*time.Second, func() bool {
		var n int
		err := wt.db.QueryRow(`SELECT count(*) FROM chat_outbox WHERE state = 'sent' AND json_extract(message, '$.text') = 'recovered work report'`).Scan(&n)
		return err == nil && n == 1
	})
	if turns > 0 {
		return
	}
	api = connect()
	remindIn(t, api, 10*time.Minute, "reply (quiet)")
	stop()
	wt.clock().advance(11 * time.Minute)
	stop, owner, _ = wt.start(t)
	wake = wt.wokenN(t, owner, sv.ID, 2)[1]
	if strings.Contains(wake, "Pending work report") || !strings.Contains(wake, "delivery: sent") {
		t.Fatalf("reported item requested another rendering: %s", wake)
	}
}
