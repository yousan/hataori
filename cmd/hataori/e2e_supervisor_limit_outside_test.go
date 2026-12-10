package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// A send with outside sources that the supervisor's usage limit holds keeps
// them with its text, and the wake that carries it marks the conversation it
// goes to before its agent reads it, also when that wake was stored before a
// restart. One without sources leaves the wake unmarked (#1909).
func TestSupervisorLimitHeldMessageKeepsItsOutsideSources(t *testing.T) {
	source := control.OutsideText{Kind: "web", ID: "https://example.invalid/held"}
	for _, tc := range []struct {
		name    string
		outside []control.OutsideText
		restart bool
	}{
		{"marked", []control.OutsideText{source}, false},
		{"marked, stored before a restart", []control.OutsideText{source}, true},
		{"unmarked", nil, false},
		{"unmarked, stored before a restart", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			wt := newWakeTest(t)
			var running atomic.Pointer[core.Core]
			prev := hooksAt(t, wt.r.root).core
			hooksAt(t, wt.r.root).core = func(c *core.Core) { prev(c); running.Store(c) }
			stop, owner, sv := wt.start(t)
			defer func() { stop() }()
			sendAndRead(t, owner, sv.ID, "limit", "fail limit")
			wt.read(t, wt.ended(t, sv.ID, 2))
			end := wt.stopEnd(t)
			turns, wakes := wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))

			caller := control.Caller{Principal: "boss", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend}
			in := control.Input{Text: "reply held hello", Outside: tc.outside}
			if err := running.Load().As(caller).Send(ctx, sv.ID, "held", in, control.Deliver); err != nil {
				t.Fatal(err)
			}
			if n := wt.heldCount(); n != 1 {
				t.Fatalf("%d messages kept during the stop, want 1", n)
			}
			var raw string
			if err := wt.db.QueryRow(`SELECT outside FROM supervisor_held WHERE scope = 'c1'`).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var kept []control.OutsideText
			if err := json.Unmarshal([]byte(raw), &kept); err != nil || !slices.Equal(kept, tc.outside) {
				t.Fatalf("the held message's outside sources %s (%v), want %v", raw, err, tc.outside)
			}
			wt.noTurn(t, sv.ID, turns, "after the held message")

			if tc.restart {
				// The next waker stores the wake that carries the message
				// and its hook stops it before sending; the one after the
				// restart sends the stored wake it loads.
				stopped := errors.New("stopped here")
				h := func(at string) error {
					if at == "stored" {
						return stopped
					}
					return nil
				}
				stop()
				// The stop ends while the daemon is down, as in limitHeld.
				if _, err := wt.r.writableDB(t).Exec(`UPDATE supervisor_stops SET active = 0 WHERE scope = 'c1'`); err != nil {
					t.Fatal(err)
				}
				wt.hook.Store(&h)
				stop, owner, _ = wt.start(t)
				eventually(t, "the wake that carries the message to be stored", 10*time.Second, func() bool {
					var n int
					wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope = 'c1' AND wake IS NOT NULL`).Scan(&n)
					return n == 1
				})
				if got := wt.wakes(t, sv.ID); len(got) != wakes {
					t.Fatalf("%d wakes before the restart, want %d: the stored wake is not sent yet", len(got), wakes)
				}
				stop()
				stop, owner, _ = wt.start(t)
			} else {
				wt.until(t, end)
			}
			got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
			if !strings.Contains(got, "\n> reply held hello\n") {
				t.Fatalf("the wake after the stop does not give the held message:\n%s", got)
			}
			if n := wt.heldCount(); n != 0 {
				t.Errorf("%d messages still kept after the wake that gave them", n)
			}

			// The wake's turn, and so its conversation, carries the
			// sources: its agent was given the text marked.
			var turn string
			if err := wt.db.QueryRow(`SELECT u.outside FROM turns u JOIN sessions s ON s.id = u.session_id
				WHERE s.thread_id = ? ORDER BY u.id DESC LIMIT 1`, int64(sv.ID)).Scan(&turn); err != nil {
				t.Fatal(err)
			}
			var marks []control.OutsideText
			if err := json.Unmarshal([]byte(turn), &marks); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(marks, tc.outside) {
				t.Errorf("the wake's turn is marked by %v, want %v", marks, tc.outside)
			}
		})
	}
}
