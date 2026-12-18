package supervisor

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// Inputs here are normalized domain facts, not service-output captures.

// readOnce returns a resolver that authorizes and reads only want, records
// the calls and serves fact.
func readOnce(t *testing.T, want surface.MessageRef, fact ReferenceFact, calls *[]string) ReferenceResolver {
	return ReferenceResolver{
		Authorize: func(_ context.Context, ref surface.MessageRef) error {
			if ref != want {
				t.Errorf("authorized %#v, want %#v", ref, want)
			}
			*calls = append(*calls, "authorize")
			return nil
		},
		Read: func(_ context.Context, ref surface.MessageRef) (ReferenceFact, error) {
			if ref != want {
				t.Errorf("read %#v, want %#v", ref, want)
			}
			*calls = append(*calls, "read")
			return fact, nil
		},
	}
}

func noReads(t *testing.T) ReferenceResolver {
	return ReferenceResolver{
		Authorize: func(context.Context, surface.MessageRef) error { t.Error("unexpected authorization"); return nil },
		Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) {
			t.Error("unexpected read")
			return ReferenceFact{}, errors.New("unexpected read")
		},
	}
}

func TestReferenceRecordsOldReplyReadOnce(t *testing.T) {
	recent, reply, trigger := referenceMessage("recent"), referenceMessage("reply"), referenceMessage("trigger")
	recent.Text = "RECENT"
	reply.Time = reply.Time.Add(-365 * 24 * time.Hour)
	reply.Author = surface.Author{Kind: surface.Bot, ID: "fetched-author", Name: "fetched name"}
	// Three-byte runes straddle the 4-KB limit: the bound keeps whole runes.
	reply.Text = strings.Repeat("界", 1366)
	nested := referenceMessage("nested").Ref
	reply.ReplyTo = &nested
	reply.Files = []surface.RemoteFile{{Name: "file", URL: "https://example.invalid/file"}}
	reply.Forwarded = []surface.ForwardedMessage{{Text: "REPLY_FORWARD", Files: reply.Files}}
	trigger.ReplyTo = &reply.Ref
	trigger.Forwarded = []surface.ForwardedMessage{{Text: "TRIGGER_FORWARD"}}
	var calls []string
	in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(recent)}}
	got, err := ResolveMessageReferenceRecords(context.Background(), in, readOnce(t, reply.Ref, referenceAvailable(reply), &calls))
	if err != nil || len(got) != 4 || !reflect.DeepEqual(calls, []string{"authorize", "read"}) {
		t.Fatalf("records = %#v, %v; calls %v", got, err, calls)
	}
	r := got[1]
	want := strings.Repeat("界", 1365)
	if r.Ref != reply.Ref || r.Author != reply.Author || !r.Time.Equal(reply.Time) || !r.Reply ||
		r.State != ReferenceAvailable || r.Body != want || !r.Truncated || r.Outside {
		t.Fatalf("fetched reply record = %#v", r)
	}
	for i, body := range []string{"RECENT", want, "REPLY_FORWARD", "TRIGGER_FORWARD"} {
		if got[i].Body != body {
			t.Fatalf("record %d body = %q, want %q", i, got[i].Body, body)
		}
	}
	if got[2].Ref != reply.Ref || got[2].Author != (surface.Author{}) || !got[2].Outside {
		t.Fatalf("fetched forward lost outside attribution: %#v", got[2])
	}

	// An already supplied reply is read zero times and appears once.
	short := reply
	short.Text = "SUPPLIED"
	f := referenceAvailable(short)
	for name, in := range map[string]ReferenceInput{
		"recent":       {Trigger: trigger, Recent: []ReferenceFact{f, referenceAvailable(recent), f}},
		"reply":        {Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(recent)}, Reply: &f},
		"recent+reply": {Trigger: trigger, Recent: []ReferenceFact{f}, Reply: &f},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ResolveMessageReferenceRecords(context.Background(), in, noReads(t))
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, r := range got {
				if r.Ref == short.Ref && r.Source == ReferenceMessage {
					n++
					if r.Body != "SUPPLIED" || !r.Reply {
						t.Fatalf("supplied reply record = %#v", r)
					}
				}
			}
			if n != 1 {
				t.Fatalf("supplied reply appears %d times: %#v", n, got)
			}
		})
	}
}

func TestReferenceRecordsOwnForwardAndOmissionStates(t *testing.T) {
	own, trigger := referenceMessage("own"), referenceMessage("trigger")
	own.Own = true
	own.Text = "OWN_BODY_SENTINEL"
	own.Forwarded = []surface.ForwardedMessage{{Text: "OWN_FORWARD_SENTINEL"}}
	trigger.ReplyTo = &own.Ref
	trigger.Forwarded = []surface.ForwardedMessage{{Text: "OUTSIDE"}}
	for _, thread := range []int{0, 42} {
		fact := referenceAvailable(own)
		fact.OwnThread = 0
		if thread > 0 {
			fact.OwnThread = 42
		}
		var calls []string
		got, err := ResolveMessageReferenceRecords(context.Background(), ReferenceInput{Trigger: trigger}, readOnce(t, own.Ref, fact, &calls))
		if err != nil || len(got) != 2 {
			t.Fatalf("own records = %#v, %v", got, err)
		}
		r := got[0]
		if r.OwnThread != fact.OwnThread || r.Withheld != (thread == 0) || r.Body != "" || r.Truncated || r.TextBudget != 0 {
			t.Fatalf("own record = %#v", r)
		}
		// The trigger's forward keeps an unknown author and outside attribution.
		if f := got[1]; f.Source != ReferenceForward || !f.Outside || f.Author != (surface.Author{}) || f.Body != "OUTSIDE" {
			t.Fatalf("forward record = %#v", f)
		}
	}
	for _, state := range []ReferenceState{ReferenceDeleted, ReferenceUnreadable} {
		var calls []string
		fact := ReferenceFact{Ref: own.Ref, State: state}
		got, err := ResolveMessageReferenceRecords(context.Background(), ReferenceInput{Trigger: trigger}, readOnce(t, own.Ref, fact, &calls))
		if err != nil || len(got) != 2 || got[0].State != state || !got[0].Reply || got[0].Body != "" || got[0].Author != (surface.Author{}) {
			t.Fatalf("state %d records = %#v, %v", state, got, err)
		}
	}
}

// hookContext runs hook whenever the operation checks for cancellation, so a
// callback's buffer can change after Read returned but before planning.
type hookContext struct {
	context.Context
	hook func()
}

func (c hookContext) Err() error {
	c.hook()
	return c.Context.Err()
}

func TestReferenceRecordsOwnTheirSnapshot(t *testing.T) {
	recent, reply, trigger := referenceMessage("recent"), referenceMessage("reply"), referenceMessage("trigger")
	recent.Text = "RECENT"
	reply.Text = "REPLY"
	reply.Forwarded = []surface.ForwardedMessage{{Text: "REPLY_FORWARD_0"}, {Text: "REPLY_FORWARD_1"}}
	trigger.ReplyTo = &reply.Ref
	trigger.Forwarded = []surface.ForwardedMessage{{Text: "TRIGGER_FORWARD_0"}, {Text: "TRIGGER_FORWARD_1"}}
	in := ReferenceInput{Trigger: trigger, Recent: []ReferenceFact{referenceAvailable(recent)}}
	held := referenceAvailable(reply)
	armed := false
	ctx := hookContext{Context: context.Background(), hook: func() {
		if !armed {
			return
		}
		armed = false
		// The callback still holds the message it returned.
		held.Message.Text = "SUBSTITUTE"
		fw := held.Message.Forwarded
		fw[0], fw[1] = fw[1], fw[0]
	}}
	resolver := ReferenceResolver{
		Authorize: func(context.Context, surface.MessageRef) error {
			// The caller's buffers change while the operation runs.
			in.Recent[0].Message.Text = "SUBSTITUTE"
			in.Trigger.Forwarded[0], in.Trigger.Forwarded[1] = in.Trigger.Forwarded[1], in.Trigger.Forwarded[0]
			return nil
		},
		Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) {
			armed = true
			return held, nil
		},
	}
	got, err := ResolveMessageReferenceRecords(ctx, in, resolver)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, r := range got {
		bodies = append(bodies, r.Body)
	}
	want := []string{"RECENT", "REPLY", "REPLY_FORWARD_0", "REPLY_FORWARD_1", "TRIGGER_FORWARD_0", "TRIGGER_FORWARD_1"}
	if !reflect.DeepEqual(bodies, want) {
		t.Fatalf("bodies = %q, want %q", bodies, want)
	}
	if held.Message.Text != "SUBSTITUTE" || in.Recent[0].Message.Text != "SUBSTITUTE" {
		t.Fatal("test did not change the buffers")
	}
}

func TestReferenceRecordsFailuresReturnNothing(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &reply.Ref
	failure := errors.New("transport failure")
	mismatch := map[string]func(*ReferenceFact){
		"other id":      func(f *ReferenceFact) { f.Ref.ID = "other"; f.Message.Ref.ID = "other" },
		"other thread":  func(f *ReferenceFact) { f.Ref.Conv.Thread = "other"; f.Message.Ref.Conv.Thread = "other" },
		"other channel": func(f *ReferenceFact) { f.Ref.Conv.Channel = "other"; f.Message.Ref.Conv.Channel = "other" },
		"deleted other": func(f *ReferenceFact) { *f = ReferenceFact{Ref: f.Ref, State: ReferenceDeleted}; f.Ref.ID = "other" },
	}
	stages := []string{"refused", "transport", "before", "after authorize", "after read", "missing reader", "missing authority"}
	for name := range mismatch {
		stages = append(stages, name)
	}
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reads := 0
			resolver := ReferenceResolver{
				Authorize: func(context.Context, surface.MessageRef) error {
					switch stage {
					case "refused":
						return failure
					case "after authorize":
						cancel()
					}
					return nil
				},
				Read: func(_ context.Context, ref surface.MessageRef) (ReferenceFact, error) {
					reads++
					fact := referenceAvailable(reply)
					switch stage {
					case "transport":
						return ReferenceFact{}, failure
					case "after read":
						cancel()
					}
					if change := mismatch[stage]; change != nil {
						change(&fact)
					}
					return fact, nil
				},
			}
			switch stage {
			case "before":
				cancel()
			case "missing reader":
				resolver.Read = nil
			case "missing authority":
				resolver.Authorize = nil
			}
			got, err := ResolveMessageReferenceRecords(ctx, ReferenceInput{Trigger: trigger}, resolver)
			if err == nil || got != nil {
				t.Fatalf("partial records = %#v, %v", got, err)
			}
			if reads > 1 {
				t.Fatalf("read %d times", reads)
			}
			if mismatch[stage] != nil && !errors.Is(err, errReferenceRecordSource) {
				t.Fatalf("mismatched source not refused by the exact-reference guard: %v", err)
			}
			if (stage == "refused" || stage == "transport") && !errors.Is(err, failure) {
				t.Fatalf("lost failure: %v", err)
			}
			if (stage == "before" || stage == "after authorize" || stage == "after read") && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
		})
	}
}
