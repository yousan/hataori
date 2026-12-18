package supervisor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These tests compose the production order reducer, completion projector, wake
// partitioner and wake materializer into one path. Every input is a normalized
// fixture fact, not decoded service or agent output. The callbacks' authority
// checks and persistence receipts are fixture facts as well: nothing here routes
// a live wake or stores a durable mark.

const (
	composedScope                       = "scope"
	composedWorker     control.ThreadID = 21
	composedBystander  control.ThreadID = 22
	composedSupervisor control.ThreadID = 42
	composedText                        = "OUTSIDE-TEXT-MARKER"
)

// composedOrder is an approved, confirmed order that the supervisor's thread
// sent to worker in its turn named by action.
func composedOrder(worker control.ThreadID, action string, provenance workerOrderTextOrigin) workerOrderFact {
	return workerOrderFact{
		Origin:     workerOrderOrigin{Scope: composedScope, Thread: composedSupervisor, Turn: "order-turn-" + action, Action: action},
		Worker:     worker,
		Kind:       workerOrderSend,
		Approved:   true,
		Confirmed:  true,
		Provenance: provenance,
	}
}

// composedHistory feeds facts, in order, through the production reducer.
func composedHistory(t *testing.T, worker control.ThreadID, facts ...workerOrderFact) workerOrderHistory {
	t.Helper()
	h := workerOrderHistory{Scope: composedScope, Worker: worker}
	for _, fact := range facts {
		var result workerOrderReduction
		h, result = reduceWorkerOrder(h, fact)
		if result != workerOrderRecorded {
			t.Fatalf("order %s: %s", fact.Origin.Action, result)
		}
	}
	return h
}

// composedCompletion is worker's completed turn, reported to the supervisor's
// thread at event position pos. The event's own provenance is clean: the
// producing turn read no outside text itself, so only an inherited order origin
// can make it outside.
func composedCompletion(worker control.ThreadID, turn int64, pos uint64) (workerCompletionAttribution, workerCompletionEvent) {
	c := workerCompletionAttribution{Scope: composedScope, Worker: worker, Turn: turn}
	e := workerCompletionEvent{
		Scope:       composedScope,
		ID:          WakeItemID{Position: pos},
		Origin:      WakeOrigin{Thread: worker, Turn: turn},
		TargetScope: composedScope,
		Target:      composedSupervisor,
		Provenance:  WakeClean,
	}
	return c, e
}

func composedDestination(conversation string, generation uint64) wakeDestination {
	return wakeDestination{Scope: composedScope, Thread: composedSupervisor, Conversation: conversation, Generation: generation}
}

// composedLive is the fixture's destination state. live is the incarnation the
// fixture asserts holds authority now; marked are the origins whose marks the
// fixture asserts were durably recorded for each incarnation.
type composedLive struct {
	t      *testing.T
	live   wakeDestination
	marked map[wakeDestination][]WakeOrigin
	calls  []string
	// failMark makes the mark fail; afterMark runs once a mark succeeded.
	failMark  bool
	afterMark func(*composedLive)
	// markReceipt, when set, is the receipt a mark returns instead of its binding.
	markReceipt *wakeDestination
}

func newComposedLive(t *testing.T, live wakeDestination) *composedLive {
	return &composedLive{t: t, live: live, marked: make(map[wakeDestination][]WakeOrigin)}
}

func (l *composedLive) callbacks() wakeMaterializer {
	return wakeMaterializer{
		Authorize: func(_ context.Context, b wakeDestination) error {
			l.calls = append(l.calls, "authorize")
			if b != l.live {
				return errors.New("stale destination")
			}
			return nil
		},
		Mark: func(_ context.Context, b wakeDestination, group WakeGroup) (wakeDestination, error) {
			l.calls = append(l.calls, "mark-begin")
			if l.failMark || b != l.live {
				l.calls = append(l.calls, "mark-failed")
				return b, errors.New("mark not recorded")
			}
			for _, item := range group.Items {
				l.marked[b] = append(l.marked[b], item.Origin)
			}
			l.calls = append(l.calls, "mark-end")
			if l.afterMark != nil {
				l.afterMark(l)
			}
			if l.markReceipt != nil {
				return *l.markReceipt, nil
			}
			return b, nil
		},
		Read: func(_ context.Context, b wakeDestination, item WakeItem) (wakeDestination, wakeItemText, error) {
			l.calls = append(l.calls, "read")
			if item.Provenance == WakeOutside && !slices.Contains(l.marked[b], item.Origin) {
				l.t.Errorf("read outside item %+v before its origin was marked for %+v", item, b)
			}
			return b, wakeItemText{Item: item, Text: composedText}, nil
		},
	}
}

// composedPath runs one completion through the production projector,
// partitioner and materializer. It stops at the first refusal.
func composedPath(ctx context.Context, h workerOrderHistory, c workerCompletionAttribution, e workerCompletionEvent, d wakeDestination, l *composedLive) (WakeItem, wakeGroupText, error) {
	item, err := projectWorkerCompletion(h, c, e)
	if err != nil {
		return WakeItem{}, wakeGroupText{}, err
	}
	groups, err := PartitionWakeItems([]WakeItem{item})
	if err != nil {
		return item, wakeGroupText{}, err
	}
	if len(groups) != 1 {
		return item, wakeGroupText{}, fmt.Errorf("one completion made %d groups", len(groups))
	}
	text, err := materializeWakeGroup(ctx, d, groups[0], l.callbacks())
	return item, text, err
}

// An accepted marked order followed by a clean order still makes the worker's
// completed turn outside text, and its origin is marked before the first read.
// This fails when the projector stops inheriting retained order provenance or
// when the materializer reads outside text without first marking it.
func TestWorkerCompletionWakeKeepsApprovedOutsideOrder(t *testing.T) {
	h := composedHistory(t, composedWorker,
		composedOrder(composedWorker, "marked", workerOrderOutside),
		composedOrder(composedWorker, "later-clean", workerOrderClean))
	c, e := composedCompletion(composedWorker, 8, 90)
	d := composedDestination("original", 1)
	l := newComposedLive(t, d)

	item, got, err := composedPath(context.Background(), h, c, e, d, l)
	if err != nil {
		t.Fatalf("composed path refused: %v", err)
	}
	want := WakeItem{ID: e.ID, Origin: WakeOrigin{Thread: composedWorker, Turn: 8}, Target: composedSupervisor, Provenance: WakeOutside}
	if item != want {
		t.Fatalf("completion lost the marked order's origin: got %+v, want %+v", item, want)
	}
	if got.Destination != d || len(got.Items) != 1 || got.Items[0].Item != want || got.Items[0].Text != composedText {
		t.Fatalf("materialized %+v", got)
	}
	wantCalls := []string{"authorize", "mark-begin", "mark-end", "authorize", "read", "authorize"}
	if !reflect.DeepEqual(l.calls, wantCalls) {
		t.Fatalf("mark did not finish before the first read: calls %v, want %v", l.calls, wantCalls)
	}
	if !reflect.DeepEqual(l.marked[d], []WakeOrigin{want.Origin}) {
		t.Fatalf("marked %v, want the producing turn %v", l.marked[d], want.Origin)
	}
}

// An unrelated clean completion is a group of its own and is read unmarked.
// Replacing the destination changes the incarnation that is marked and read,
// never the producing turn that the completion keeps.
func TestWorkerCompletionWakeSeparatesCleanAndKeepsTurnAcrossReplacement(t *testing.T) {
	outsideHistory := composedHistory(t, composedWorker,
		composedOrder(composedWorker, "marked", workerOrderOutside),
		composedOrder(composedWorker, "later-clean", workerOrderClean))
	cleanHistory := composedHistory(t, composedBystander,
		composedOrder(composedBystander, "unrelated-clean", workerOrderClean))
	oc, oe := composedCompletion(composedWorker, 8, 90)
	cc, ce := composedCompletion(composedBystander, 3, 91)
	outside, err := projectWorkerCompletion(outsideHistory, oc, oe)
	if err != nil || outside.Provenance != WakeOutside {
		t.Fatalf("outside completion: %+v %v", outside, err)
	}
	clean, err := projectWorkerCompletion(cleanHistory, cc, ce)
	if err != nil || clean.Provenance != WakeClean {
		t.Fatalf("clean completion: %+v %v", clean, err)
	}
	groups, err := PartitionWakeItems([]WakeItem{outside, clean})
	wantGroups := []WakeGroup{
		{Target: composedSupervisor, Provenance: WakeOutside, Items: []WakeItem{outside}},
		{Target: composedSupervisor, Provenance: WakeClean, Items: []WakeItem{clean}},
	}
	if err != nil || !reflect.DeepEqual(groups, wantGroups) {
		t.Fatalf("groups %+v %v, want %+v", groups, err, wantGroups)
	}

	original := composedDestination("original", 1)
	l := newComposedLive(t, original)
	got, err := materializeWakeGroup(context.Background(), original, groups[1], l.callbacks())
	if err != nil || len(got.Items) != 1 || got.Items[0].Item != clean {
		t.Fatalf("clean group: %+v %v", got, err)
	}
	if slices.Contains(l.calls, "mark-begin") || len(l.marked) != 0 {
		t.Fatalf("clean group invoked mark: calls %v, marked %v", l.calls, l.marked)
	}

	// The supervisor's conversation is replaced, and the worker is given another
	// clean order in the replacement, before the outside group is materialized.
	replacement := composedDestination("replacement", 2)
	l.live = replacement
	l.calls = nil
	outsideHistory = composedHistory(t, composedWorker, append(slices.Clone(outsideHistory.Accepted),
		composedOrder(composedWorker, "replacement-clean", workerOrderClean))...)
	again, err := projectWorkerCompletion(outsideHistory, oc, oe)
	if err != nil || again != outside {
		t.Fatalf("replacement changed the completion: %+v %v, want %+v", again, err, outside)
	}
	groups, err = PartitionWakeItems([]WakeItem{again})
	if err != nil || len(groups) != 1 {
		t.Fatalf("groups %+v %v", groups, err)
	}
	got, err = materializeWakeGroup(context.Background(), replacement, groups[0], l.callbacks())
	if err != nil || got.Destination != replacement || len(got.Items) != 1 || got.Items[0].Item != outside {
		t.Fatalf("replacement materialized %+v %v", got, err)
	}
	if got.Items[0].Item.Origin != (WakeOrigin{Thread: composedWorker, Turn: 8}) {
		t.Fatalf("producing turn changed: %+v", got.Items[0].Item.Origin)
	}
	if !reflect.DeepEqual(l.marked[replacement], []WakeOrigin{outside.Origin}) || len(l.marked[original]) != 0 {
		t.Fatalf("marked %v, want only the producing turn in the replacement", l.marked)
	}
}

// Wrong attribution, a failed mark and a stale destination each return no text.
func TestWorkerCompletionWakeRefusesWithoutText(t *testing.T) {
	cases := []string{"wrong-scope", "wrong-target-scope", "wrong-completion-turn", "wrong-event-turn", "failed-marking", "stale-before-mark", "stale-after-mark", "stale-mark-receipt"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			h := composedHistory(t, composedWorker,
				composedOrder(composedWorker, "marked", workerOrderOutside),
				composedOrder(composedWorker, "later-clean", workerOrderClean))
			c, e := composedCompletion(composedWorker, 8, 90)
			d := composedDestination("original", 1)
			l := newComposedLive(t, d)
			replacement := composedDestination("replacement", 2)
			switch name {
			case "wrong-scope":
				e.Scope = "other"
			case "wrong-target-scope":
				e.TargetScope = "other"
			case "wrong-completion-turn":
				c.Turn = 9
			case "wrong-event-turn":
				e.Origin.Turn = 9
			case "failed-marking":
				l.failMark = true
			case "stale-before-mark":
				l.live = replacement
			case "stale-after-mark":
				l.afterMark = func(l *composedLive) { l.live = replacement }
			case "stale-mark-receipt":
				l.markReceipt = &replacement
			}
			_, got, err := composedPath(context.Background(), h, c, e, d, l)
			if err == nil || !reflect.DeepEqual(got, wakeGroupText{}) {
				t.Fatalf("returned text: %+v %v", got, err)
			}
			if strings.Contains(err.Error(), composedText) {
				t.Fatalf("error carries text: %v", err)
			}
			if slices.Contains(l.calls, "read") {
				t.Fatalf("read before refusing: calls %v", l.calls)
			}
		})
	}
}
