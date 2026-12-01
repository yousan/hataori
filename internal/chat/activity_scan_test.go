package chat

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Like the store's position query, this source seeks before materializing
// payloads. Count payload reads, not just bytes surviving the renderer.
type activityHistoryAPI struct {
	control.API
	events                    []control.Event
	start                     uint64
	after                     []uint64
	filters                   []control.Filter
	reads, oldReads, oldBytes int
}

func (a *activityHistoryAPI) Events(ctx context.Context, f control.Filter, after uint64) (<-chan control.Event, error) {
	a.after = append(a.after, after)
	a.filters = append(a.filters, f)
	out := make(chan control.Event)
	go func() {
		defer close(out)
		i := sort.Search(len(a.events), func(i int) bool { return a.events[i].Pos > after })
		for _, e := range a.events[i:] {
			if f.Thread != 0 && e.Thread != f.Thread {
				continue
			}
			a.reads++
			if e.Pos < a.start {
				a.oldReads++
				a.oldBytes += len(e.Data)
			}
			select {
			case out <- e:
			case <-ctx.Done():
				return
			}
		}
		select {
		case out <- control.Event{Kind: control.CaughtUp}:
		case <-ctx.Done():
		}
		<-ctx.Done()
	}()
	return out, nil
}

func TestActivityReconstructionDoesNotRereadHistoricalPayloads(t *testing.T) {
	for _, turns := range []int{0, 1000} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("history=%d/restart=%t", turns, restart), func(t *testing.T) {
				a := &activityHistoryAPI{}
				appendEvent := func(thread control.ThreadID, kind control.EventKind, data string) {
					a.events = append(a.events, control.Event{Pos: uint64(len(a.events) + 1), Thread: thread, Kind: kind, Data: []byte(data)})
				}
				for i := 0; i < turns; i++ {
					appendEvent(1, "turn_started", fmt.Sprintf(`{"session":9,"turn":%d}`, i+100))
					for j := 0; j < 10; j++ {
						appendEvent(1, "tool_ended", `{"session":9,"activity":"HISTORICAL `+strings.Repeat("x", 4096)+`"}`)
					}
					appendEvent(1, "turn_ended", `{"session":9,"outcome":"completion"}`)
				}
				a.start = uint64(len(a.events) + 1)
				appendEvent(1, "turn_started", `{"session":9,"turn":77}`)
				appendEvent(2, "tool_ended", `{"session":9,"activity":"FOREIGN THREAD"}`)
				appendEvent(1, "tool_ended", `{"session":8,"activity":"FOREIGN SESSION"}`)
				appendEvent(1, "tool_started", `{"session":9,"id":"current","tool":"shell","activity":"command: echo current"}`)
				appendEvent(1, "tool_ended", `{"session":9,"id":"current","tool":"shell","activity":"result: current"}`)
				end := control.Event{Thread: 1, Pos: uint64(len(a.events) + 1), Data: []byte(`{"session":9,"turn":77,"outcome":"completion"}`)}
				r := &reader{api: a, quiet: map[control.ThreadID]*quiet{}, known: map[control.ThreadID]bool{}, quietAfter: time.Hour}
				if restart {
					// Rebuild the existing reader state as show does after cursor
					// recovery. This baseline catch-up is not attachment replay.
					if err := r.catchUp(context.Background(), 1, end.Pos); err != nil {
						t.Fatal(err)
					}
				} else {
					for _, e := range a.events {
						if e.Thread == 1 {
							r.track(e)
						}
					}
				}
				if q := r.quiet[1]; q == nil || q.turn != a.start {
					t.Fatal("turn-start position was not retained/restored")
				}
				a.after, a.filters = nil, nil
				a.reads, a.oldReads, a.oldBytes = 0, 0, 0
				// Reconstruct twice: an end-event cursor replay must have the
				// same bounded reads and deterministic file bytes.
				var first string
				for replay := 0; replay < 2; replay++ {
					got, err := turnActivity(context.Background(), r, end)
					if err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(got, "command: echo current") || !strings.Contains(got, "result: current") || strings.Contains(got, "FOREIGN") || strings.Contains(got, "HISTORICAL") {
						t.Fatalf("incorrect turn/session/thread content: %s", got)
					}
					if replay == 0 {
						first = got
					} else if got != first {
						t.Fatal("replay changed attachment bytes")
					}
				}
				if a.oldReads != 0 || a.oldBytes != 0 || a.reads != 8 {
					t.Fatalf("attachment reread history: total=%d old=%d oldBytes=%d", a.reads, a.oldReads, a.oldBytes)
				}
				for i, after := range a.after {
					if after != a.start-1 || a.filters[i].Thread != end.Thread {
						t.Fatalf("unbounded or incorrectly routed subscription: after=%d filter=%+v", after, a.filters[i])
					}
				}
			})
		}
	}
}

func TestActivityReconstructionFailsClosedWithoutMatchingStart(t *testing.T) {
	for _, start := range []uint64{0, 1, 2, 10} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			a := &activityHistoryAPI{events: []control.Event{
				{Thread: 1, Pos: 1, Kind: "tool_ended", Data: []byte(`{"session":9,"activity":"must not publish"}`)},
				{Thread: 1, Pos: 2, Kind: "turn_started", Data: []byte(`{"session":9,"turn":88}`)},
				{Thread: 1, Pos: 3, Kind: "tool_ended", Data: []byte(`{"session":9,"activity":"wrong turn"}`)},
			}}
			r := &reader{api: a, quiet: map[control.ThreadID]*quiet{1: {turn: start}}}
			got, _ := turnActivity(context.Background(), r, control.Event{Thread: 1, Pos: 4, Data: []byte(`{"session":9,"turn":77,"outcome":"completion"}`)})
			if got != "" {
				t.Fatal("published activity without matching turn start")
			}
			if (start == 0 || start == 10) && len(a.after) != 0 {
				t.Fatal("missing/invalid retained position triggered reconstruction")
			}
		})
	}
}

func TestActivityScanWaitsForItsSubscription(t *testing.T) {
	h := &heldEvents{release: make(chan struct{}), send: []control.Event{
		{Thread: 1, Pos: 10, Kind: "turn_started"}, {Kind: control.CaughtUp},
	}}
	r := &reader{api: h, quiet: map[control.ThreadID]*quiet{1: {turn: 10}}}
	returnsAfterItsSubscription(t, h, func() {
		if err := scanActivityTurn(context.Background(), r, control.Event{Thread: 1, Pos: 12}, func(control.Event) {}); err != nil {
			t.Error(err)
		}
	})
}
