package supervisor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Normalized policy inputs, not service/agent captures.
func materializeFixture() (wakeDestination, WakeGroup) {
	d := wakeDestination{Scope: "scope", Thread: 42, Conversation: "original", Generation: 1}
	a := WakeItem{ID: WakeItemID{Position: 7}, Origin: WakeOrigin{Thread: 8, Turn: 3}, Target: 42, Provenance: WakeOutside}
	b := a
	b.ID.Part = 1
	b.Origin = WakeOrigin{Thread: 9, Turn: 4}
	return d, WakeGroup{Target: 42, Provenance: WakeOutside, Items: []WakeItem{a, b}}
}

func TestMaterializeWakeGroupOrdering(t *testing.T) {
	for _, provenance := range []WakeProvenance{WakeClean, WakeOutside} {
		t.Run(fmt.Sprint(provenance), func(t *testing.T) {
			d, g := materializeFixture()
			g.Provenance = provenance
			for i := range g.Items {
				g.Items[i].Provenance = provenance
			}
			original := append([]WakeItem(nil), g.Items...)
			var calls []string
			marked := false
			cb := wakeMaterializer{
				Authorize: func(_ context.Context, b wakeDestination) error {
					if b != d {
						t.Fatal("binding changed")
					}
					calls = append(calls, "authorize")
					return nil
				},
				Mark: func(_ context.Context, b wakeDestination, group WakeGroup) (wakeDestination, error) {
					calls = append(calls, "mark")
					if !reflect.DeepEqual(group, g) {
						t.Fatal("mark lost attribution")
					}
					marked = true
					group.Items[0].Origin.Turn = 999 // callback cannot mutate read attribution
					return b, nil
				},
				Read: func(_ context.Context, b wakeDestination, item WakeItem) (wakeDestination, wakeItemText, error) {
					if provenance == WakeOutside && !marked {
						t.Fatal("read before durable mark")
					}
					calls = append(calls, "read")
					return b, wakeItemText{item, "OUTSIDE-MARKER"}, nil
				},
			}
			got, err := materializeWakeGroup(context.Background(), d, g, cb)
			if err != nil || got.Destination != d || len(got.Items) != 2 {
				t.Fatalf("result: %+v %v", got, err)
			}
			for i, item := range got.Items {
				if item.Item != original[i] || item.Text != "OUTSIDE-MARKER" {
					t.Fatal("lost exact item/text")
				}
			}
			want := []string{"authorize", "authorize", "read", "authorize", "read", "authorize"}
			if provenance == WakeOutside {
				want = []string{"authorize", "mark", "authorize", "read", "authorize", "read", "authorize"}
			}
			if !reflect.DeepEqual(calls, want) || !reflect.DeepEqual(g.Items, original) {
				t.Fatalf("calls %v; input %v", calls, g)
			}
		})
	}
}

func TestMaterializeWakeGroupRefusesWithoutText(t *testing.T) {
	cases := []string{"unknown", "mixed", "target", "other-thread", "origin", "conflicting-event", "empty", "bad-destination", "missing-authorize", "missing-mark", "missing-read", "authorize-error", "mark-error", "mark-receipt", "read-error", "read-receipt", "read-item", "replacement-before-mark", "replacement-after-mark", "replacement-during-read", "replacement-final-read", "cancel-before", "cancel-mark", "cancel-read", "later-read-error"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d, g := materializeFixture()
			live := d
			authorizes, reads, marks := 0, 0, 0
			cb := wakeMaterializer{
				Authorize: func(_ context.Context, b wakeDestination) error {
					authorizes++
					if b != live || name == "authorize-error" {
						return errors.New("OUTSIDE-MARKER")
					}
					return nil
				},
				Mark: func(_ context.Context, b wakeDestination, _ WakeGroup) (wakeDestination, error) {
					marks++
					if name == "mark-error" {
						return b, errors.New("OUTSIDE-MARKER")
					}
					if name == "replacement-before-mark" {
						live.Generation++
						return live, errors.New("stale")
					}
					if name == "replacement-after-mark" {
						live.Generation++
					}
					if name == "mark-receipt" {
						b.Conversation = "replacement"
					}
					if name == "cancel-mark" {
						cancel()
					}
					return b, nil
				},
				Read: func(_ context.Context, b wakeDestination, item WakeItem) (wakeDestination, wakeItemText, error) {
					reads++
					if name == "replacement-during-read" || name == "replacement-final-read" && reads == len(g.Items) {
						live.Generation++
					}
					if name == "read-receipt" {
						b.Generation++
					}
					if name == "read-item" {
						item.Origin.Turn++
					}
					if name == "cancel-read" {
						cancel()
					}
					var err error
					if name == "read-error" || name == "later-read-error" && reads == 2 {
						err = errors.New("OUTSIDE-MARKER")
					}
					return b, wakeItemText{item, "OUTSIDE-MARKER"}, err
				},
			}
			switch name {
			case "unknown":
				g.Provenance = WakeProvenanceUnknown
			case "mixed":
				g.Items[1].Provenance = WakeClean
			case "target":
				g.Items[1].Target++
			case "other-thread":
				// A self-consistent group for another thread must not be
				// authorized, marked or read for this destination.
				g.Target++
				for i := range g.Items {
					g.Items[i].Target = g.Target
				}
			case "origin":
				g.Items[1].Origin.Turn = 0
			case "conflicting-event":
				g.Items[1].ID = g.Items[0].ID
			case "empty":
				g.Items = nil
			case "bad-destination":
				d.Generation = 0
			case "missing-authorize":
				cb.Authorize = nil
			case "missing-mark":
				cb.Mark = nil
			case "missing-read":
				cb.Read = nil
			case "cancel-before":
				cancel()
			}
			got, err := materializeWakeGroup(ctx, d, g, cb)
			if err == nil || !reflect.DeepEqual(got, wakeGroupText{}) || strings.Contains(fmt.Sprint(got, err), "OUTSIDE-MARKER") {
				t.Fatalf("did not fail closed: %+v %v", got, err)
			}
			switch name {
			case "unknown", "mixed", "target", "other-thread", "origin", "conflicting-event", "empty", "bad-destination", "missing-authorize", "missing-read", "cancel-before":
				if authorizes != 0 || marks != 0 || reads != 0 {
					t.Fatalf("called back on invalid input: %d authorizes, %d marks, %d reads", authorizes, marks, reads)
				}
			}
			switch name {
			case "unknown", "mixed", "target", "other-thread", "origin", "conflicting-event", "empty", "bad-destination", "missing-authorize", "missing-mark", "missing-read", "authorize-error", "mark-error", "mark-receipt", "replacement-before-mark", "replacement-after-mark", "cancel-before", "cancel-mark":
				if reads != 0 {
					t.Fatalf("read text on failed gate: %d reads, %d marks", reads, marks)
				}
			}
		})
	}
}
