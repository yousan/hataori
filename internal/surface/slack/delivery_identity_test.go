package slack

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are outbound encoder round trips and explicit normalized planner
// inputs, not fabricated Slack responses or claims about history decoding.
func TestDeliveryMetadata(t *testing.T) {
	for _, key := range []string{"opaque-1", " key \n", "雪\"\\\x00<>&"} {
		data, err := encodeDeliveryMetadata(key)
		if err != nil {
			t.Fatal(err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(data, &envelope); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"event_type": "hataori_outbox", "event_payload": map[string]any{"key": key}}
		if !reflect.DeepEqual(envelope, want) {
			t.Fatalf("outbound metadata = %#v, want only fixed envelope and exact key", envelope)
		}
		var normalized deliveryMetadata
		if err := json.Unmarshal(data, &normalized); err != nil {
			t.Fatal(err)
		}
		if got, ok := deliveryMetadataKey(normalized); !ok || got != key {
			t.Fatalf("key round trip = %q, %v", got, ok)
		}
	}
	for _, key := range []string{"", string([]byte{0xff})} {
		if data, err := encodeDeliveryMetadata(key); err == nil || data != nil {
			t.Fatal("invalid key must not be silently changed or encoded")
		}
	}
	for _, m := range []deliveryMetadata{
		{}, {"foreign", map[string]string{"key": "key"}},
		{deliveryEventType, map[string]string{"other": "key"}},
		{deliveryEventType, map[string]string{"key": ""}},
		{deliveryEventType, map[string]string{"key": string([]byte{0xff})}},
		{deliveryEventType, map[string]string{"key": "key", "text": "private"}},
	} {
		if _, ok := deliveryMetadataKey(m); ok {
			t.Fatalf("accepted foreign or malformed envelope: %#v", m)
		}
	}
}

func deliveryTestPlan(t *testing.T, p *deliveryPlanner, conv surface.Conversation, key string, action deliveryAction) deliveryPlan {
	t.Helper()
	plan, err := p.plan(conv, key)
	if err != nil || plan.action != action {
		t.Fatalf("plan = %#v, %v; want action %v", plan, err, action)
	}
	if action == deliveryWait && (plan.ticket != nil || plan.ref.ID != "") {
		t.Fatal("waiting issued operation or success evidence")
	}
	return plan
}

func deliveryTestPost(t *testing.T, p *deliveryPlanner, conv surface.Conversation, key string) deliveryPlan {
	t.Helper()
	read := deliveryTestPlan(t, p, conv, key, deliveryReconcile)
	if !p.reconciled(read.ticket, deliveryHistory{Conv: conv, Key: key, Complete: true}) {
		t.Fatal("authoritative no-match refused")
	}
	return deliveryTestPlan(t, p, conv, key, deliveryPost)
}

func TestDeliveryAcceptedAndRepeatedCalls(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	ref := surface.MessageRef{Conv: conv, ID: "message"}
	var p deliveryPlanner
	read := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
	deliveryTestPlan(t, &p, conv, "key", deliveryWait)
	if p.posted(read.ticket, deliveryResult{true, "key", ref}) {
		t.Fatal("read ticket accepted as a write")
	}
	deliveryTestPlan(t, &p, conv, "key", deliveryWait)
	if !p.reconciled(read.ticket, deliveryHistory{Conv: conv, Key: "key", Complete: true}) {
		t.Fatal("no-match refused")
	}
	post := deliveryTestPlan(t, &p, conv, "key", deliveryPost)
	for range 3 {
		deliveryTestPlan(t, &p, conv, "key", deliveryWait)
	}
	if p.reconciled(post.ticket, deliveryHistory{Conv: conv, Key: "key", Complete: true}) {
		t.Fatal("write ticket accepted as a read")
	}
	if !p.posted(post.ticket, deliveryResult{true, "key", ref}) {
		t.Fatal("accepted matching post refused")
	}
	if p.posted(post.ticket, deliveryResult{}) || p.reconciled(read.ticket, deliveryHistory{}) {
		t.Fatal("replayed result changed accepted state")
	}
	for range 3 {
		if got := deliveryTestPlan(t, &p, conv, "key", deliveryReuse); got.ref != ref || got.ticket != nil {
			t.Fatal("accepted post was not reused exactly")
		}
	}
}

func TestDeliveryUncertainResultsRequireFreshReconciliation(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	ref := surface.MessageRef{Conv: conv, ID: "message"}
	for name, result := range map[string]deliveryResult{
		"lost response":        {},
		"error with reference": {false, "key", ref},
		"wrong key":            {true, "other", ref},
		"missing reference":    {Accepted: true, Key: "key"},
		"wrong channel":        {true, "key", surface.MessageRef{Conv: surface.Conversation{Channel: "other", Thread: "root"}, ID: "message"}},
		"wrong thread":         {true, "key", surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "message"}},
	} {
		t.Run(name, func(t *testing.T) {
			var p deliveryPlanner
			post := deliveryTestPost(t, &p, conv, "key")
			if p.posted(post.ticket, result) {
				t.Fatal("uncertain/mismatched result became success")
			}
			read := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
			if p.posted(post.ticket, deliveryResult{true, "key", ref}) {
				t.Fatal("late write result replaced fresh reconciliation")
			}
			deliveryTestPlan(t, &p, conv, "key", deliveryWait)
			if !p.reconciled(read.ticket, deliveryHistory{conv, "key", true, []deliveryCandidate{{ref, "key"}}}) {
				t.Fatal("lost-response recovery refused")
			}
			if got := deliveryTestPlan(t, &p, conv, "key", deliveryReuse); got.ref != ref {
				t.Fatal("recovery changed the reference")
			}
		})
	}
}

func TestDeliveryHistoryIdentityAndCompleteness(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	ref := surface.MessageRef{Conv: conv, ID: "message"}
	match := deliveryCandidate{ref, "key"}
	for name, history := range map[string]deliveryHistory{
		"unknown":                       {},
		"incomplete empty":              {Conv: conv, Key: "key"},
		"incomplete match":              {conv, "key", false, []deliveryCandidate{match}},
		"wrong conversation":            {Conv: surface.Conversation{Channel: "other", Thread: "root"}, Key: "key", Complete: true},
		"wrong thread":                  {Conv: surface.Conversation{Channel: "channel"}, Key: "key", Complete: true},
		"wrong key":                     {Conv: conv, Key: "other", Complete: true},
		"duplicate identical":           {conv, "key", true, []deliveryCandidate{match, match}},
		"duplicate distinct":            {conv, "key", true, []deliveryCandidate{match, {surface.MessageRef{Conv: conv, ID: "second"}, "key"}}},
		"missing candidate reference":   {conv, "key", true, []deliveryCandidate{{Key: "key"}}},
		"wrong candidate thread":        {conv, "key", true, []deliveryCandidate{{surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "message"}, "key"}}},
		"wrong candidate channel":       {conv, "key", true, []deliveryCandidate{{surface.MessageRef{Conv: surface.Conversation{Channel: "other", Thread: "root"}, ID: "message"}, "key"}}},
		"missing candidate key":         {conv, "key", true, []deliveryCandidate{{Ref: ref}}},
		"invalid candidate after match": {conv, "key", true, []deliveryCandidate{match, {Key: "other"}}},
	} {
		t.Run(name, func(t *testing.T) {
			var p deliveryPlanner
			read := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
			if p.reconciled(read.ticket, history) {
				t.Fatal("incomplete/ambiguous/mismatched evidence accepted")
			}
			fresh := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
			if fresh.ticket == read.ticket || p.reconciled(read.ticket, deliveryHistory{Conv: conv, Key: "key", Complete: true}) {
				t.Fatal("stale read reused")
			}
			deliveryTestPlan(t, &p, conv, "key", deliveryWait)
		})
	}
}

func TestDeliveryIsolationAndDifferentExistingKeys(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	ref := surface.MessageRef{Conv: conv, ID: "message"}
	var p deliveryPlanner
	read := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
	if !p.reconciled(read.ticket, deliveryHistory{conv, "key", true, []deliveryCandidate{{ref, "other"}}}) {
		t.Fatal("different existing key prevented authoritative no-match")
	}
	post := deliveryTestPlan(t, &p, conv, "key", deliveryPost)
	if !p.posted(post.ticket, deliveryResult{true, "key", ref}) {
		t.Fatal("post refused")
	}
	for _, id := range []deliveryIdentity{
		{conv, "other"}, {conv, " key"},
		{surface.Conversation{Channel: "channel"}, "key"},
		{surface.Conversation{Channel: "channel", Thread: "other"}, "key"},
		{surface.Conversation{Channel: "other", Thread: "root"}, "key"},
	} {
		read := deliveryTestPlan(t, &p, id.conv, id.key, deliveryReconcile)
		otherRef := surface.MessageRef{Conv: id.conv, ID: "own-message"}
		if !p.reconciled(read.ticket, deliveryHistory{id.conv, id.key, true, []deliveryCandidate{{otherRef, id.key}}}) {
			t.Fatal("isolated recovery refused")
		}
		if got := deliveryTestPlan(t, &p, id.conv, id.key, deliveryReuse); got.ref != otherRef {
			t.Fatal("identity reused another reference")
		}
	}
	if got := deliveryTestPlan(t, &p, conv, "key", deliveryReuse); got.ref != ref {
		t.Fatal("another identity changed the original")
	}
}

func TestDeliveryRestartAndForeignTickets(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	ref := surface.MessageRef{Conv: conv, ID: "message"}
	var prior, restarted deliveryPlanner
	post := deliveryTestPost(t, &prior, conv, "key")
	read := deliveryTestPlan(t, &restarted, conv, "key", deliveryReconcile)
	if restarted.posted(post.ticket, deliveryResult{true, "key", ref}) || restarted.posted(nil, deliveryResult{}) || restarted.reconciled(nil, deliveryHistory{}) {
		t.Fatal("foreign or missing ticket accepted")
	}
	copyTicket := *read.ticket
	if restarted.reconciled(&copyTicket, deliveryHistory{Conv: conv, Key: "key", Complete: true}) {
		t.Fatal("copied ticket accepted")
	}
	if !prior.posted(post.ticket, deliveryResult{true, "key", ref}) {
		t.Fatal("prior acceptance refused")
	}
	deliveryTestPlan(t, &restarted, conv, "key", deliveryWait)
	if !restarted.reconciled(read.ticket, deliveryHistory{conv, "key", true, []deliveryCandidate{{ref, "key"}}}) {
		t.Fatal("restart recovery refused")
	}
	if got := deliveryTestPlan(t, &restarted, conv, "key", deliveryReuse); got.ref != ref {
		t.Fatal("restart lost existing identity")
	}
	var again deliveryPlanner
	deliveryTestPlan(t, &again, conv, "key", deliveryReconcile)
}

func TestDeliveryInvalidIdentity(t *testing.T) {
	var p deliveryPlanner
	for _, id := range []deliveryIdentity{
		{surface.Conversation{}, "key"}, {surface.Conversation{Thread: "root"}, "key"},
		{surface.Conversation{Channel: "channel"}, ""}, {surface.Conversation{Channel: "channel"}, string([]byte{0xff})},
	} {
		if plan, err := p.plan(id.conv, id.key); err == nil || plan.action != deliveryWait || plan.ticket != nil {
			t.Fatal("invalid identity admitted")
		}
	}
	if len(p.states) != 0 {
		t.Fatal("invalid identity created state")
	}
}

func TestDeliveryAbandonedAttemptAndAuthoritativeNoMatch(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	var p deliveryPlanner
	read := deliveryTestPlan(t, &p, conv, "key", deliveryReconcile)
	if p.reconciled(read.ticket, deliveryHistory{}) || len(p.states) != 0 {
		t.Fatal("abandoned read must leave no evidence or retained entry")
	}
	post := deliveryTestPost(t, &p, conv, "key")
	if p.posted(post.ticket, deliveryResult{}) || len(p.states) != 0 {
		t.Fatal("abandoned post must leave no evidence or retained entry")
	}
	// This is explicitly authoritative normalized input covering the earlier
	// attempt, not a claim that any particular service read offers consistency.
	// A new complete no-match can permit a fresh attempt after uncertainty.
	fresh := deliveryTestPost(t, &p, conv, "key")
	if fresh.ticket == post.ticket {
		t.Fatal("uncertain post reused its spent ticket")
	}
	deliveryTestPlan(t, &p, conv, "key", deliveryWait)
}
