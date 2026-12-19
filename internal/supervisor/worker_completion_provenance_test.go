package supervisor

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Normalized policy facts; these do not decode invented service/agent output.
func completionFixture() (workerOrderHistory, workerCompletionAttribution, workerCompletionEvent) {
	h := workerOrderHistory{Scope: "scope", Worker: 21}
	c := workerCompletionAttribution{Scope: "scope", Worker: 21, Turn: 8}
	e := workerCompletionEvent{Scope: "scope", ID: WakeItemID{Position: 90, Part: 2}, Origin: WakeOrigin{Thread: 21, Turn: 8}, TargetScope: "scope", Target: 42, Provenance: WakeClean}
	return h, c, e
}

func completionOrder(action string, origin workerOrderTextOrigin) workerOrderFact {
	return workerOrderFact{Origin: workerOrderOrigin{Scope: "scope", Thread: 42, Turn: "PRIVATE-ORDER-MARKER-" + action, Action: action}, Worker: 21, Kind: workerOrderSend, Approved: true, Confirmed: true, Provenance: origin}
}

func TestWorkerCompletionRetainsOrderProvenance(t *testing.T) {
	h, c, e := completionFixture()
	for _, fact := range []workerOrderFact{completionOrder("first", workerOrderOutside), completionOrder("later-clean", workerOrderClean), completionOrder("other-outside", workerOrderOutside), completionOrder("replacement-clean", workerOrderClean)} {
		var result workerOrderReduction
		h, result = reduceWorkerOrder(h, fact)
		c.Turn++
		e.Origin.Turn = c.Turn
		e.ID.Position++
		if result != workerOrderRecorded {
			t.Fatal(result)
		}
		// Serialization/reload and arrival-independent ordering retain all origins.
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		var reloaded workerOrderHistory
		if err := json.Unmarshal(raw, &reloaded); err != nil {
			t.Fatal(err)
		}
		for _, history := range []workerOrderHistory{h, reloaded} {
			before, _ := json.Marshal(history)
			got, err := projectWorkerCompletion(history, c, e)
			if err != nil || got != (WakeItem{ID: e.ID, Origin: e.Origin, Target: e.Target, Provenance: WakeOutside}) {
				t.Fatalf("lost inherited provenance: %+v %v", got, err)
			}
			if strings.Contains(fmt.Sprint(got, err), "PRIVATE-ORDER-MARKER") {
				t.Fatal("private order origin exposed")
			}
			groups, err := PartitionWakeItems([]WakeItem{got})
			if err != nil || len(groups) != 1 || groups[0].Provenance != WakeOutside {
				t.Fatal("cannot partition inherited outside completion")
			}
			after, _ := json.Marshal(history)
			if string(before) != string(after) {
				t.Fatal("mutated retained history")
			}
		}
	}
	// Either retained outside order independently keeps the completion outside.
	for _, i := range []int{0, 2} {
		single := workerOrderHistory{Scope: h.Scope, Worker: h.Worker, Accepted: []workerOrderFact{h.Accepted[i]}}
		got, err := projectWorkerCompletion(single, c, e)
		if err != nil || got.Provenance != WakeOutside {
			t.Fatalf("lost origin %d: %+v %v", i, got, err)
		}
	}
}

func TestWorkerCompletionExplicitCleanAndOutside(t *testing.T) {
	for _, orders := range [][]workerOrderFact{nil, {completionOrder("clean", workerOrderClean)}} {
		for _, provenance := range []WakeProvenance{WakeClean, WakeOutside} {
			h, c, e := completionFixture()
			h.Accepted = orders
			e.Provenance = provenance
			got, err := projectWorkerCompletion(h, c, e)
			if err != nil || got.Provenance != provenance || got.ID != e.ID || got.Origin != e.Origin || got.Target != e.Target {
				t.Fatalf("changed exact completion: %+v %v", got, err)
			}
		}
	}
}

func TestWorkerCompletionRefusesUnknownOrMismatchedFacts(t *testing.T) {
	cases := []string{"unknown-history", "bad-worker-history", "bad-order", "unknown-order-origin", "unapproved", "unconfirmed", "duplicate-order", "conflicting-order", "scope", "worker", "turn", "event-scope", "event-worker", "event-turn", "event-id", "target-scope", "target", "unknown-provenance", "invalid-provenance"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			h, c, e := completionFixture()
			h.Accepted = []workerOrderFact{completionOrder("outside", workerOrderOutside)}
			switch name {
			case "unknown-history":
				h = workerOrderHistory{}
			case "bad-worker-history":
				h.Worker = 0
			case "bad-order":
				h.Accepted[0].Worker++
			case "unknown-order-origin":
				h.Accepted[0].Provenance = ""
			case "unapproved":
				h.Accepted[0].Approved = false
			case "unconfirmed":
				h.Accepted[0].Confirmed = false
			case "duplicate-order":
				h.Accepted = append(h.Accepted, h.Accepted[0])
			case "conflicting-order":
				f := h.Accepted[0]
				f.Provenance = workerOrderClean
				h.Accepted = append(h.Accepted, f)
			case "scope":
				c.Scope = "other"
			case "worker":
				c.Worker++
			case "turn":
				c.Turn = 0
			case "event-scope":
				e.Scope = "other"
			case "event-worker":
				e.Origin.Thread++
			case "event-turn":
				e.Origin.Turn++
			case "event-id":
				e.ID.Position = 0
			case "target-scope":
				e.TargetScope = "other"
			case "target":
				e.Target = 0
			case "unknown-provenance":
				e.Provenance = WakeProvenanceUnknown
			case "invalid-provenance":
				e.Provenance = 255
			}
			before, _ := json.Marshal(h)
			got, err := projectWorkerCompletion(h, c, e)
			if err == nil || !reflect.DeepEqual(got, WakeItem{}) || strings.Contains(fmt.Sprint(got, err), "PRIVATE-ORDER-MARKER") {
				t.Fatalf("accepted unverifiable completion: %+v %v", got, err)
			}
			after, _ := json.Marshal(h)
			if string(before) != string(after) {
				t.Fatal("mutated refused history")
			}
		})
	}
}
