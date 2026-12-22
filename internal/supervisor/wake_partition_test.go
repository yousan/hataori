package supervisor

import (
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized-policy fixtures, not service or event-decoder captures.
func normalizedWake(pos uint64, target control.ThreadID, provenance WakeProvenance) WakeItem {
	return WakeItem{ID: WakeItemID{Position: pos}, Origin: WakeOrigin{Thread: 7, Turn: 3}, Target: target, Provenance: provenance}
}

func TestWakePartitionSeparatesTargetAndProvenance(t *testing.T) {
	// Deliberately unsorted positions: preserving source order is independent of
	// position ordering. Marked and clean reminders are ordinary attributed items.
	clean := normalizedWake(9, 10, WakeClean)
	markedReminder := normalizedWake(2, 10, WakeOutside)
	otherTarget := normalizedWake(4, 20, WakeOutside)
	cleanReminder := normalizedWake(1, 20, WakeClean)
	cleanLater := normalizedWake(3, 10, WakeClean)
	markedLater := normalizedWake(8, 10, WakeOutside)
	items := []WakeItem{clean, markedReminder, otherTarget, cleanReminder, cleanLater, markedLater, clean, markedReminder}
	before := slices.Clone(items)
	got, err := PartitionWakeItems(items)
	want := []WakeGroup{
		{Target: 10, Provenance: WakeClean, Items: []WakeItem{clean, cleanLater}},
		{Target: 10, Provenance: WakeOutside, Items: []WakeItem{markedReminder, markedLater}},
		{Target: 20, Provenance: WakeOutside, Items: []WakeItem{otherTarget}},
		{Target: 20, Provenance: WakeClean, Items: []WakeItem{cleanReminder}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %#v, %v; want %#v", got, err, want)
	}
	if !slices.Equal(items, before) {
		t.Fatal("input changed")
	}
	again, err := PartitionWakeItems(items)
	if err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("nondeterministic grouping = %#v, %v", again, err)
	}
	got[0].Items[0].Target = 99
	if !slices.Equal(items, before) || again[0].Items[0].Target != 10 {
		t.Fatal("output aliases input or another result")
	}
}

func TestWakePartitionOriginSurvivesConversationReplacement(t *testing.T) {
	// One thread's old marked turn produced a reminder. Its later clean turn and
	// another destination must not turn the old reminder clean. There is no
	// current-conversation parameter from which this reducer could infer a mark.
	reminder := normalizedWake(11, 50, WakeOutside)
	reminder.Origin = WakeOrigin{Thread: 8, Turn: 1}
	newTurn := normalizedWake(12, 50, WakeClean)
	newTurn.Origin = WakeOrigin{Thread: 8, Turn: 2}
	otherTurn := normalizedWake(13, 60, WakeClean)
	otherTurn.Origin = WakeOrigin{Thread: 8, Turn: 3}
	// Independent originating turns with the same explicit destination/provenance
	// can group; the origin attached to each item remains unchanged.
	nextReminder := normalizedWake(14, 50, WakeOutside)
	nextReminder.Origin = WakeOrigin{Thread: 9, Turn: 4}
	got, err := PartitionWakeItems([]WakeItem{reminder, newTurn, otherTurn, nextReminder})
	want := []WakeGroup{
		{Target: 50, Provenance: WakeOutside, Items: []WakeItem{reminder, nextReminder}},
		{Target: 50, Provenance: WakeClean, Items: []WakeItem{newTurn}},
		{Target: 60, Provenance: WakeClean, Items: []WakeItem{otherTurn}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("replacement provenance = %#v, %v", got, err)
	}
}

func TestWakePartitionIdentityPartsAndDuplicates(t *testing.T) {
	first := normalizedWake(1, 10, WakeClean)
	part := first
	part.ID.Part = 1
	part.Provenance = WakeOutside
	last := normalizedWake(2, 10, WakeClean)
	got, err := PartitionWakeItems([]WakeItem{first, part, first, part, last, last})
	want := []WakeGroup{
		{Target: 10, Provenance: WakeClean, Items: []WakeItem{first, last}},
		{Target: 10, Provenance: WakeOutside, Items: []WakeItem{part}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("identity = %#v, %v", got, err)
	}
}

func TestWakePartitionRefusesConflictsAndUnknownFacts(t *testing.T) {
	base := normalizedWake(1, 10, WakeClean)
	mutations := map[string]func(*WakeItem){
		"target":        func(i *WakeItem) { i.Target = 20 },
		"provenance":    func(i *WakeItem) { i.Provenance = WakeOutside },
		"origin thread": func(i *WakeItem) { i.Origin.Thread++ },
		"origin turn":   func(i *WakeItem) { i.Origin.Turn++ },
	}
	for name, mutate := range mutations {
		t.Run("conflicting "+name, func(t *testing.T) {
			conflict := base
			mutate(&conflict)
			for _, input := range [][]WakeItem{{base, conflict}, {conflict, base}} {
				got, err := PartitionWakeItems(input)
				if err == nil || got != nil {
					t.Fatalf("conflict accepted or partial groups returned: %#v, %v", got, err)
				}
			}
		})
	}
	missing := map[string]func(*WakeItem){
		"position":               func(i *WakeItem) { i.ID.Position = 0 },
		"target zero":            func(i *WakeItem) { i.Target = 0 },
		"target negative":        func(i *WakeItem) { i.Target = -1 },
		"origin thread zero":     func(i *WakeItem) { i.Origin.Thread = 0 },
		"origin thread negative": func(i *WakeItem) { i.Origin.Thread = -1 },
		"origin turn zero":       func(i *WakeItem) { i.Origin.Turn = 0 },
		"origin turn negative":   func(i *WakeItem) { i.Origin.Turn = -1 },
		"unknown provenance":     func(i *WakeItem) { i.Provenance = WakeProvenanceUnknown },
		"invalid provenance":     func(i *WakeItem) { i.Provenance = 99 },
	}
	for name, mutate := range missing {
		t.Run("missing "+name, func(t *testing.T) {
			item := normalizedWake(2, 10, WakeClean)
			mutate(&item)
			got, err := PartitionWakeItems([]WakeItem{base, item})
			if err == nil || got != nil {
				t.Fatalf("incomplete attribution accepted: %#v, %v", got, err)
			}
		})
	}
}

func TestWakePartitionEveryIdentityExactlyOnce(t *testing.T) {
	// Exhaust the orderings of two targets and two provenance classes, including
	// repeated identities. Expected order is computed directly from each input.
	choices := []WakeItem{normalizedWake(1, 10, WakeClean), normalizedWake(2, 10, WakeOutside), normalizedWake(3, 20, WakeClean), normalizedWake(4, 20, WakeOutside)}
	for encoding := range 1 << 12 {
		n := encoding
		input := make([]WakeItem, 6)
		for i := range input {
			input[i] = choices[n%4]
			n /= 4
		}
		got, err := PartitionWakeItems(input)
		if err != nil {
			t.Fatal(err)
		}
		accepted := make(map[WakeItemID]WakeItem)
		firstIndex := -1
		for _, group := range got {
			if group.Provenance != WakeClean && group.Provenance != WakeOutside {
				t.Fatal("unknown group provenance")
			}
			var want []WakeItem
			for _, item := range input {
				if item.Target == group.Target && item.Provenance == group.Provenance && !slices.Contains(want, item) {
					want = append(want, item)
				}
			}
			if len(want) == 0 || !slices.Equal(group.Items, want) {
				t.Fatalf("lost/reordered/mixed items: %#v -> %#v", input, got)
			}
			index := slices.Index(input, want[0])
			if index <= firstIndex {
				t.Fatal("group order is not first-seen order")
			}
			firstIndex = index
			for _, item := range group.Items {
				if _, exists := accepted[item.ID]; exists {
					t.Fatal("item accepted twice")
				}
				accepted[item.ID] = item
			}
		}
		for _, item := range input {
			if accepted[item.ID] != item {
				t.Fatalf("lost or changed item: %#v", item)
			}
		}
	}
}

func TestWakePartitionEmpty(t *testing.T) {
	for _, input := range [][]WakeItem{nil, {}} {
		got, err := PartitionWakeItems(input)
		if got != nil || err != nil {
			t.Fatalf("empty = %#v, %v", got, err)
		}
	}
}
