package supervisor

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// All inputs here are normalized records, not service/API captures.
func materializationPlan(t *testing.T, in ReferenceInput) []ReferenceEntry {
	t.Helper()
	plan, err := PlanMessageReferences(in)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestReferenceMaterializationExactSourcesAndOrder(t *testing.T) {
	a, b, trigger := referenceMessage("same-id"), referenceMessage("same-id"), referenceMessage("trigger")
	b.Ref.Conv.Thread = "other-thread"
	a.Text, b.Text, trigger.Text = "FIRST", "REPLY", "TRIGGER_NOT_SELECTED"
	// A nested reply and file metadata are never additional sources.
	nested := referenceMessage("nested").Ref
	b.ReplyTo = &nested
	b.Files = []surface.RemoteFile{{Name: "FILE_SENTINEL", URL: "https://example.invalid/file"}}
	b.Forwarded = []surface.ForwardedMessage{{Text: "FORWARD_0"}, {Text: "FORWARD_1"}}
	trigger.Forwarded = []surface.ForwardedMessage{{Text: "TRIGGER_FORWARD"}}
	trigger.ReplyTo = &b.Ref
	f := referenceAvailable(b)
	in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(a), f, f}, Reply: &f}
	before, _ := json.Marshal(in)
	plan := materializationPlan(t, in)
	got, err := MaterializeMessageReferences(plan, in)
	if err != nil || len(got) != 5 {
		t.Fatalf("records = %#v, %v", got, err)
	}
	for i, body := range []string{"FIRST", "REPLY", "FORWARD_0", "FORWARD_1", "TRIGGER_FORWARD"} {
		if got[i].ReferenceEntry != plan[i] || got[i].Body != body || got[i].Truncated {
			t.Fatalf("record %d = %#v; want plan attribution and %q", i, got[i], body)
		}
	}
	if got[0].Reply || !got[1].Reply || got[0].Ref == got[1].Ref {
		t.Fatal("conversation identity or deduplication lost")
	}
	after, _ := json.Marshal(in)
	if string(before) != string(after) {
		t.Fatal("input mutated")
	}
	// Equal IDs in another channel or the channel itself also remain distinct.
	for _, conv := range []surface.Conversation{{Channel: "other-channel", Thread: "chat"}, {Channel: "channel"}} {
		b.Ref.Conv = conv
		f = referenceAvailable(b)
		trigger.ReplyTo = &b.Ref
		in = ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(a)}, Reply: &f}
		got, err = MaterializeMessageReferences(materializationPlan(t, in), in)
		if err != nil || got[0].Body != "FIRST" || got[1].Body != "REPLY" || got[0].Ref == got[1].Ref {
			t.Fatalf("cross-conversation selection = %#v, %v", got, err)
		}
	}
}

func TestReferenceMaterializationByteBound(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "exact": strings.Repeat("a", 4096), "ascii": strings.Repeat("a", 4097),
		"three-byte": strings.Repeat("界", 1366), "four-byte": strings.Repeat("a", 4095) + "😀tail",
		"boundary": strings.Repeat("界", 1365) + "a" + "界",
	} {
		t.Run(name, func(t *testing.T) {
			m, trigger := referenceMessage("source"), referenceMessage("trigger")
			m.Text = body
			trigger.Forwarded = []surface.ForwardedMessage{{Text: body}}
			in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(m)}}
			got, err := MaterializeMessageReferences(materializationPlan(t, in), in)
			if err != nil || len(got) != 2 {
				t.Fatalf("records = %#v, %v", got, err)
			}
			// Build the expected maximal prefix by whole code points, separately
			// from the implementation's byte-boundary selection.
			want := ""
			for _, r := range body {
				if len(want)+utf8.RuneLen(r) > 4096 {
					break
				}
				want += string(r)
			}
			for _, r := range got {
				if r.Body != want || len(r.Body) > 4096 || !utf8.ValidString(r.Body) || r.Truncated != (want != body) {
					t.Fatalf("bounded record = %#v; want %d bytes, truncated %v", r, len(want), want != body)
				}
			}
		})
	}
}

func TestReferenceMaterializationOmittedBodies(t *testing.T) {
	trigger, own := referenceMessage("trigger"), referenceMessage("own")
	own.Own = true
	own.Text = "OWN_BODY_SENTINEL"
	own.Forwarded = []surface.ForwardedMessage{{Text: "OWN_FORWARD_SENTINEL"}}
	trigger.ReplyTo = &own.Ref
	for _, known := range []bool{false, true} {
		f := referenceAvailable(own)
		if known {
			f.OwnThread = 42
		}
		in := ReferenceInput{Trigger: trigger, Reply: &f}
		plan := materializationPlan(t, in)
		got, err := MaterializeMessageReferences(plan, in)
		if err != nil || len(got) != 1 || got[0].OwnThread != f.OwnThread || got[0].Withheld != !known || got[0].Body != "" || got[0].Truncated {
			t.Fatalf("own record = %#v, %v", got, err)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "SENTINEL") {
			t.Fatal("own text escaped into record")
		}
	}
	for _, state := range []ReferenceState{ReferenceUnresolved, ReferenceDeleted, ReferenceUnreadable} {
		f := ReferenceFact{Ref: own.Ref, State: state}
		in := ReferenceInput{Trigger: trigger, Reply: &f}
		plan := materializationPlan(t, in)
		got, err := MaterializeMessageReferences(plan, in)
		if err != nil || len(got) != 1 || got[0].ReferenceEntry != plan[0] || got[0].State != state || got[0].Body != "" || got[0].Truncated {
			t.Fatalf("unavailable record = %#v, %v", got, err)
		}
	}
	// The planner's explicit unresolved reply requires no invented message fact.
	in := ReferenceInput{Trigger: trigger}
	got, err := MaterializeMessageReferences(materializationPlan(t, in), in)
	if err != nil || len(got) != 1 || got[0].State != ReferenceUnresolved || got[0].Body != "" {
		t.Fatalf("unresolved reply = %#v, %v", got, err)
	}
}

func TestReferenceMaterializationForwardsAlwaysOutside(t *testing.T) {
	for _, kind := range []surface.AuthorKind{surface.Person, surface.Bot, surface.Webhook} {
		for _, own := range []bool{false, true} {
			trigger := referenceMessage("trigger")
			trigger.Author.Kind, trigger.Own = kind, own
			trigger.Forwarded = []surface.ForwardedMessage{{Text: "OUTSIDE"}}
			in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(trigger)}}
			got, err := MaterializeMessageReferences(materializationPlan(t, in), in)
			if err != nil || len(got) != 2 || !got[1].Outside || got[1].Author != (surface.Author{}) || got[1].OwnThread != 0 || got[1].Body != "OUTSIDE" {
				t.Fatalf("forward = %#v, %v", got, err)
			}
		}
	}
}

func TestReferenceMaterializationRefusesPartialResults(t *testing.T) {
	for name, mutate := range map[string]func(*ReferenceInput, []ReferenceEntry){
		"missing fact":           func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent = in.Recent[:1] },
		"wrong conversation":     func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent[1].Ref.Conv.Thread = "other" },
		"wrong message identity": func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent[1].Message.Ref.ID = "other" },
		"conflict": func(in *ReferenceInput, _ []ReferenceEntry) {
			m := *in.Recent[1].Message
			m.Text = "CONFLICT_SENTINEL"
			in.Recent = append(in.Recent, referenceAvailable(m))
		},
		"stale forward index": func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent[1].Message.Forwarded = nil },
		"changed attribution": func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent[1].Message.Author.ID = "other" },
		"changed time": func(in *ReferenceInput, _ []ReferenceEntry) {
			in.Recent[1].Message.Time = in.Recent[1].Message.Time.Add(1)
		},
		"changed own provenance": func(in *ReferenceInput, _ []ReferenceEntry) {
			in.Recent[1].Message.Own = true
			in.Recent[1].OwnThread = 5
		},
		"invalid body": func(in *ReferenceInput, _ []ReferenceEntry) { in.Recent[1].Message.Text = "\xffBODY_SENTINEL" },
		"invalid forward": func(in *ReferenceInput, _ []ReferenceEntry) {
			in.Recent[1].Message.Forwarded[0].Text = "\xffFORWARD_SENTINEL"
		},
		"changed source": func(_ *ReferenceInput, plan []ReferenceEntry) { plan[1].Source = 99 },
		"changed budget": func(_ *ReferenceInput, plan []ReferenceEntry) { plan[1].TextBudget++ },
		"changed index":  func(_ *ReferenceInput, plan []ReferenceEntry) { plan[2].ForwardIndex = -1 },
		"lost outside":   func(_ *ReferenceInput, plan []ReferenceEntry) { plan[2].Outside = false },
		"reordered plan": func(_ *ReferenceInput, plan []ReferenceEntry) { plan[0], plan[1] = plan[1], plan[0] },
	} {
		t.Run(name, func(t *testing.T) {
			a, b, trigger := referenceMessage("a"), referenceMessage("b"), referenceMessage("trigger")
			b.Forwarded = []surface.ForwardedMessage{{Text: "FORWARD_SENTINEL"}}
			in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(a), referenceAvailable(b)}}
			plan := materializationPlan(t, in)
			mutate(&in, plan)
			got, err := MaterializeMessageReferences(plan, in)
			if err == nil || got != nil {
				t.Fatalf("unsafe partial result = %#v, %v", got, err)
			}
			if strings.Contains(err.Error(), "SENTINEL") || strings.Contains(err.Error(), b.Author.Name) {
				t.Fatal("source text in diagnostics")
			}
		})
	}
	if got, err := MaterializeMessageReferences(nil, ReferenceInput{Trigger: referenceMessage("trigger")}); err != nil || !reflect.DeepEqual(got, []ReferenceRecord(nil)) {
		t.Fatalf("empty plan = %#v, %v", got, err)
	}
}
