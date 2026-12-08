package supervisor

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Inputs are normalized domain facts, not service-output captures.
func TestReferenceResolutionOneAuthorizedRead(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &reply.Ref
	// Even fetched nested references and remote metadata must not expand reads.
	nested := referenceMessage("nested")
	reply.ReplyTo = &nested.Ref
	reply.Forwarded = []surface.ForwardedMessage{{Text: "literal https://invalid.example"}}
	reply.Files = []surface.RemoteFile{{URL: "https://invalid.example/file"}}
	trigger.Forwarded = reply.Forwarded
	fact := referenceAvailable(reply)
	var calls []string
	resolver := ReferenceResolver{
		Authorize: func(ctx context.Context, ref surface.MessageRef) error {
			if ref != reply.Ref {
				t.Fatal("wrong authorization reference")
			}
			calls = append(calls, "authorize")
			return nil
		},
		Read: func(ctx context.Context, ref surface.MessageRef) (ReferenceFact, error) {
			if ref != reply.Ref || !reflect.DeepEqual(calls, []string{"authorize"}) {
				t.Fatal("read before exact authorization")
			}
			calls = append(calls, "read")
			return fact, nil
		},
	}
	got, err := ResolveMessageReferences(context.Background(), ReferenceInput{Trigger: trigger}, resolver)
	want, wantErr := PlanMessageReferences(ReferenceInput{Trigger: trigger, Reply: &fact})
	if err != nil || wantErr != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(calls, []string{"authorize", "read"}) {
		t.Fatalf("resolution = %#v, %v; calls %v", got, err, calls)
	}
}

func TestReferenceResolutionNoReadsForSuppliedContext(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.Forwarded = []surface.ForwardedMessage{{Text: "forward https://invalid.example"}}
	fact := referenceAvailable(reply)
	withReply := trigger
	withReply.ReplyTo = &reply.Ref
	for name, in := range map[string]ReferenceInput{
		"no reply":            {Trigger: trigger},
		"recent":              {Trigger: withReply, Recent: []ReferenceFact{fact}},
		"recent unavailable":  {Trigger: withReply, Recent: []ReferenceFact{{Ref: reply.Ref, State: ReferenceUnreadable}}},
		"supplied resolution": {Trigger: withReply, Reply: &fact},
	} {
		t.Run(name, func(t *testing.T) {
			// Missing callbacks are acceptable only when no new read is needed.
			got, err := ResolveMessageReferences(context.Background(), in, ReferenceResolver{})
			want, wantErr := PlanMessageReferences(in)
			if err != nil || wantErr != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("resolution = %#v, %v", got, err)
			}
		})
	}
}

func TestReferenceResolutionOutcomesAndExactBinding(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &reply.Ref
	for _, state := range []ReferenceState{ReferenceAvailable, ReferenceDeleted, ReferenceUnreadable} {
		fact := ReferenceFact{Ref: reply.Ref, State: state}
		if state == ReferenceAvailable {
			fact = referenceAvailable(reply)
		}
		t.Run(string(rune('0'+state)), func(t *testing.T) {
			resolver := ReferenceResolver{Authorize: func(context.Context, surface.MessageRef) error { return nil }, Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) { return fact, nil }}
			got, err := ResolveMessageReferences(context.Background(), ReferenceInput{Trigger: trigger}, resolver)
			if err != nil || len(got) != 1 || got[0].State != state {
				t.Fatalf("outcome = %#v, %v", got, err)
			}
		})
	}
	for name, change := range map[string]func(*ReferenceFact){
		"message id":           func(f *ReferenceFact) { f.Ref.ID = "other" },
		"channel":              func(f *ReferenceFact) { f.Ref.Conv.Channel = "other" },
		"thread":               func(f *ReferenceFact) { f.Ref.Conv.Thread = "other" },
		"available message":    func(f *ReferenceFact) { f.Message.Ref.ID = "other" },
		"unresolved":           func(f *ReferenceFact) { f.State = ReferenceUnresolved; f.Message = nil },
		"unknown":              func(f *ReferenceFact) { f.State = 99; f.Message = nil },
		"incomplete available": func(f *ReferenceFact) { f.Message = nil },
		"deleted identity":     func(f *ReferenceFact) { f.State = ReferenceDeleted; f.Message = nil; f.Ref.ID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			fact := referenceAvailable(reply)
			change(&fact)
			resolver := ReferenceResolver{Authorize: func(context.Context, surface.MessageRef) error { return nil }, Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) { return fact, nil }}
			if got, err := ResolveMessageReferences(context.Background(), ReferenceInput{Trigger: trigger}, resolver); err == nil || got != nil {
				t.Fatalf("accepted unbound result %#v, %v", got, err)
			}
		})
	}
}

func TestReferenceResolutionRefusalFailureAndCancellation(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	trigger.ReplyTo = &reply.Ref
	failure := errors.New("transport failure")
	for _, stage := range []string{"refused", "transport", "before", "after authorize", "after read", "invalid input", "missing authority", "missing reader"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reads, auths := 0, 0
			resolver := ReferenceResolver{
				Authorize: func(context.Context, surface.MessageRef) error {
					auths++
					if stage == "refused" {
						return failure
					}
					if stage == "after authorize" {
						cancel()
					}
					return nil
				},
				Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) {
					reads++
					if stage == "transport" {
						return ReferenceFact{}, failure
					}
					if stage == "after read" {
						cancel()
					}
					return referenceAvailable(reply), nil
				},
			}
			in := ReferenceInput{Trigger: trigger}
			if stage == "before" {
				cancel()
			}
			if stage == "invalid input" {
				in.Trigger.Ref.ID = ""
			}
			if stage == "missing authority" {
				resolver.Authorize = nil
			}
			if stage == "missing reader" {
				resolver.Read = nil
			}
			got, err := ResolveMessageReferences(ctx, in, resolver)
			if err == nil || got != nil {
				t.Fatalf("partial resolution = %#v, %v", got, err)
			}
			wantReads := 0
			if stage == "transport" || stage == "after read" {
				wantReads = 1
			}
			if reads != wantReads {
				t.Fatalf("read count %d, want %d", reads, wantReads)
			}
			if (stage == "transport" || stage == "refused") && !errors.Is(err, failure) {
				t.Fatalf("lost failure: %v", err)
			}
			if (stage == "before" || stage == "after authorize" || stage == "after read") && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if (stage == "before" || stage == "invalid input") && auths != 0 {
				t.Fatal("authorized invalid or canceled input")
			}
		})
	}
}

func TestReferenceResolutionOwnPostPlanning(t *testing.T) {
	reply, trigger := referenceMessage("reply"), referenceMessage("trigger")
	reply.Own = true
	reply.Forwarded = []surface.ForwardedMessage{{Text: "withheld forward"}}
	trigger.ReplyTo = &reply.Ref
	for _, known := range []bool{false, true} {
		fact := referenceAvailable(reply)
		if known {
			fact.OwnThread = 42
		}
		resolver := ReferenceResolver{Authorize: func(context.Context, surface.MessageRef) error { return nil }, Read: func(context.Context, surface.MessageRef) (ReferenceFact, error) { return fact, nil }}
		got, err := ResolveMessageReferences(context.Background(), ReferenceInput{Trigger: trigger}, resolver)
		if err != nil || len(got) != 1 || got[0].OwnThread != fact.OwnThread || got[0].Withheld != !known || got[0].TextBudget != 0 {
			t.Fatalf("own resolution = %#v, %v", got, err)
		}
	}
}
