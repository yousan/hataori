package supervisor

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized-policy fixtures, not fabricated service/API captures.
func referenceMessage(id string) surface.HistoryMessage {
	return surface.HistoryMessage{
		Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "chat"}, ID: id},
		Author: surface.Author{ID: "author", Kind: surface.Person, Name: "untrusted display name"},
		Text:   "BODY_MUST_NOT_ENTER_PLAN", Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func referenceAvailable(m surface.HistoryMessage) ReferenceFact {
	return ReferenceFact{Ref: m.Ref, State: ReferenceAvailable, Message: &m}
}

func TestReferencePlanOldReplyAndDeduplication(t *testing.T) {
	old, recent, trigger := referenceMessage("old"), referenceMessage("recent"), referenceMessage("trigger")
	old.Time = old.Time.Add(-365 * 24 * time.Hour)
	trigger.ReplyTo = &old.Ref
	f := referenceAvailable(old)
	for _, inWindow := range []bool{false, true} {
		t.Run(map[bool]string{false: "outside window", true: "inside window"}[inWindow], func(t *testing.T) {
			history := []ReferenceFact{referenceAvailable(recent)}
			if inWindow {
				history = append(history, f, f)
			}
			in := ReferenceInput{Trigger: trigger, Recent: history, Reply: &f}
			before, _ := json.Marshal(in)
			got, err := PlanMessageReferences(in)
			if err != nil || len(got) != 2 {
				t.Fatalf("plan = %#v, %v", got, err)
			}
			want := ReferenceEntry{Ref: old.Ref, Source: ReferenceMessage, ForwardIndex: -1, State: ReferenceAvailable,
				Author: old.Author, Time: old.Time, Reply: true, TextBudget: 4096}
			if got[1] != want || got[0].Ref != recent.Ref || got[0].Reply {
				t.Fatalf("plan = %#v; reply want %#v", got, want)
			}
			after, _ := json.Marshal(in)
			if string(before) != string(after) {
				t.Fatal("input mutated")
			}
			encoded, _ := json.Marshal(got)
			if strings.Contains(string(encoded), old.Text) {
				t.Fatal("body escaped into plan")
			}
		})
	}
	// An already available reply needs no second resolution.
	got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{f}})
	if err != nil || len(got) != 1 || !got[0].Reply {
		t.Fatalf("history resolution = %#v, %v", got, err)
	}
}

func TestReferencePlanConversationIdentity(t *testing.T) {
	a, trigger := referenceMessage("same-id"), referenceMessage("trigger")
	for _, conv := range []surface.Conversation{{Channel: "other-channel", Thread: "chat"}, {Channel: "channel", Thread: "other-chat"}, {Channel: "channel"}} {
		b := a
		b.Ref.Conv = conv
		b.Own = true
		own := referenceAvailable(b)
		own.OwnThread = 71
		trigger.ReplyTo = &b.Ref
		got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(a)}, Reply: &own})
		if err != nil || len(got) != 2 || got[0].Ref != a.Ref || got[0].Reply || got[0].OwnThread != 0 || got[1].Ref != b.Ref || !got[1].Reply || got[1].OwnThread != 71 {
			t.Fatalf("cross-conversation plan = %#v, %v", got, err)
		}
		// Provenance from another conversation cannot resolve the requested reply.
		trigger.ReplyTo = &a.Ref
		if got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Reply: &own}); err == nil || got != nil {
			t.Fatalf("wrong-conversation resolution accepted: %#v, %v", got, err)
		}
	}
}

func TestReferencePlanOwnPosts(t *testing.T) {
	own, trigger := referenceMessage("own"), referenceMessage("trigger")
	own.Own = true
	own.Forwarded = []surface.ForwardedMessage{{Text: "OWN_FORWARD_MUST_NOT_ESCAPE"}}
	trigger.ReplyTo = &own.Ref
	for _, known := range []bool{false, true} {
		f := referenceAvailable(own)
		if known {
			f.OwnThread = 42
		}
		got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Reply: &f})
		if err != nil || len(got) != 1 {
			t.Fatalf("own plan = %#v, %v", got, err)
		}
		e := got[0]
		if e.OwnThread != f.OwnThread || e.Withheld != !known || e.TextBudget != 0 || !e.Reply || e.Source != ReferenceMessage {
			t.Fatalf("own provenance = %#v", e)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "MUST_NOT") {
			t.Fatal("own body escaped")
		}
	}
}

func TestReferencePlanForwardsAlwaysOutside(t *testing.T) {
	for _, author := range []surface.Author{{Kind: surface.Person, ID: "trusted-person"}, {Kind: surface.Bot, ID: "bot"}, {Kind: surface.Webhook, ID: "webhook"}} {
		for _, own := range []bool{false, true} {
			m := referenceMessage("trigger")
			m.Author, m.Own = author, own
			m.Forwarded = []surface.ForwardedMessage{{Text: "FORWARD_0"}, {Text: "FORWARD_1"}}
			got, err := PlanMessageReferences(ReferenceInput{Trigger: m})
			if err != nil || len(got) != 2 {
				t.Fatalf("forwards = %#v, %v", got, err)
			}
			// Recent inclusion must not change the trigger's forward plan,
			// including when the forwarding account is the driver's own.
			withRecent, err := PlanMessageReferences(ReferenceInput{Trigger: m, Recent: []ReferenceFact{referenceAvailable(m)}})
			if err != nil || len(withRecent) != 3 || !reflect.DeepEqual(withRecent[1:], got) {
				t.Fatalf("trigger forwards depend on recent window: %#v, %v", withRecent, err)
			}
			for i, e := range got {
				if e.Source != ReferenceForward || e.Ref != m.Ref || e.ForwardIndex != i || !e.Outside || e.Author != (surface.Author{}) || e.OwnThread != 0 || e.TextBudget != 4096 || e.State != ReferenceAvailable || e.Time != m.Time {
					t.Fatalf("forward attribution = %#v", e)
				}
			}
		}
	}
	// Recent and reply references may themselves contain forwarded snapshots.
	m, trigger := referenceMessage("source"), referenceMessage("trigger")
	m.Forwarded = []surface.ForwardedMessage{{Text: "FORWARD"}}
	trigger.ReplyTo = &m.Ref
	f := referenceAvailable(m)
	got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{f}, Reply: &f})
	if err != nil || len(got) != 2 || got[1].Ref != m.Ref || !got[1].Outside {
		t.Fatalf("source forwards = %#v, %v", got, err)
	}
	// Trigger already in history must not duplicate its forward entries.
	got, err = PlanMessageReferences(ReferenceInput{Trigger: m, Recent: []ReferenceFact{f}})
	if err != nil || len(got) != 2 {
		t.Fatalf("duplicate trigger = %#v, %v", got, err)
	}
}

func TestReferencePlanResolutionStates(t *testing.T) {
	m, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &m.Ref
	for _, state := range []ReferenceState{ReferenceUnresolved, ReferenceDeleted, ReferenceUnreadable} {
		f := ReferenceFact{Ref: m.Ref, State: state}
		got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger, Reply: &f})
		want := ReferenceEntry{Ref: m.Ref, Source: ReferenceMessage, ForwardIndex: -1, State: state, Reply: true}
		if err != nil || !reflect.DeepEqual(got, []ReferenceEntry{want}) {
			t.Fatalf("state %v = %#v, %v", state, got, err)
		}
	}
	got, err := PlanMessageReferences(ReferenceInput{Trigger: trigger})
	if err != nil || len(got) != 1 || got[0].State != ReferenceUnresolved || !got[0].Time.IsZero() || got[0].TextBudget != 0 {
		t.Fatalf("missing resolution = %#v, %v", got, err)
	}
	// Zero time is retained, never reconstructed from an opaque message ID.
	m.Time = time.Time{}
	f := referenceAvailable(m)
	got, err = PlanMessageReferences(ReferenceInput{Trigger: trigger, Reply: &f})
	if err != nil || len(got) != 1 || !got[0].Time.IsZero() {
		t.Fatalf("invented time = %#v, %v", got, err)
	}
}

func TestReferencePlanRefusesMissingAndConflictingFacts(t *testing.T) {
	m, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &m.Ref
	base := referenceAvailable(m)
	tests := map[string]func(*ReferenceInput){
		"missing trigger":         func(in *ReferenceInput) { in.Trigger.Ref.ID = "" },
		"missing trigger channel": func(in *ReferenceInput) { in.Trigger.Ref.Conv.Channel = "" },
		"missing reply identity":  func(in *ReferenceInput) { r := surface.MessageRef{}; in.Trigger.ReplyTo = &r },
		"unsolicited reply":       func(in *ReferenceInput) { in.Trigger.ReplyTo = nil },
		"mismatched resolution":   func(in *ReferenceInput) { in.Reply.Ref.ID = "other" },
		"missing message":         func(in *ReferenceInput) { in.Reply.Message = nil },
		"wrong message":           func(in *ReferenceInput) { in.Reply.Message.Ref.Conv.Thread = "other" },
		"missing author":          func(in *ReferenceInput) { in.Reply.Message.Author.ID = "" },
		"unknown author kind":     func(in *ReferenceInput) { in.Reply.Message.Author.Kind = 99 },
		"negative author kind":    func(in *ReferenceInput) { in.Reply.Message.Author.Kind = -1 },
		"non-own provenance":      func(in *ReferenceInput) { in.Reply.OwnThread = 1 },
		"negative provenance":     func(in *ReferenceInput) { in.Reply.OwnThread = -1 },
		"negative own provenance": func(in *ReferenceInput) { in.Reply.Message.Own = true; in.Reply.OwnThread = -1 },
		"unknown state":           func(in *ReferenceInput) { in.Reply.State = 99 },
		"deleted with message":    func(in *ReferenceInput) { in.Reply.State = ReferenceDeleted },
		"unreadable with message": func(in *ReferenceInput) { in.Reply.State = ReferenceUnreadable },
		"unresolved with message": func(in *ReferenceInput) { in.Reply.State = ReferenceUnresolved },
		"unavailable with provenance": func(in *ReferenceInput) {
			in.Reply.Message = nil
			in.Reply.State = ReferenceUnreadable
			in.Reply.OwnThread = 1
		},
		"conflicting own":          func(in *ReferenceInput) { in.Recent = []ReferenceFact{base}; in.Reply.Message.Own = true },
		"conflicting author":       func(in *ReferenceInput) { in.Recent = []ReferenceFact{base}; in.Reply.Message.Author.ID = "other" },
		"conflicting body":         func(in *ReferenceInput) { in.Recent = []ReferenceFact{base}; in.Reply.Message.Text = "changed" },
		"conflicting availability": func(in *ReferenceInput) { in.Recent = []ReferenceFact{{Ref: m.Ref, State: ReferenceDeleted}} },
		"incomplete recent":        func(in *ReferenceInput) { in.Recent = []ReferenceFact{{}} },
		"conflicting trigger": func(in *ReferenceInput) {
			f := referenceAvailable(trigger)
			f.Message.Text = "different"
			in.Recent = []ReferenceFact{f}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			f := referenceAvailable(m)
			in := ReferenceInput{Trigger: trigger, Reply: &f}
			mutate(&in)
			got, err := PlanMessageReferences(in)
			if err == nil || got != nil {
				t.Fatalf("unsafe partial plan = %#v, %v", got, err)
			}
			// Refusal diagnostics do not echo supplied body or display names.
			if strings.Contains(err.Error(), m.Text) || strings.Contains(err.Error(), m.Author.Name) {
				t.Fatal("source text in error")
			}
		})
	}
}
