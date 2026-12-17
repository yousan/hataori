package supervisor

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized application-owned facts, not service-output captures.
type interleavedReferenceCall struct {
	in         ReferenceInput
	fact       ReferenceFact
	authorized chan struct{}
	reading    chan struct{}
	release    chan struct{}
	done       chan interleavedReferenceResult
}

type interleavedReferenceResult struct {
	records []ReferenceRecord
	err     error
	auth    []surface.MessageRef
	reads   []surface.MessageRef
}

func newInterleavedReferenceCall(marker string, conv surface.Conversation) *interleavedReferenceCall {
	reply := referenceMessage("same-reply-id")
	reply.Ref.Conv = conv
	reply.Text = marker + "_BODY"
	reply.Author = surface.Author{Kind: surface.Person, ID: marker + "_author", Name: marker + " name"}
	if marker == "B" {
		reply.Time = reply.Time.Add(time.Hour)
	}
	reply.Forwarded = []surface.ForwardedMessage{{Text: marker + "_REPLY_FORWARD"}}
	trigger := referenceMessage("same-trigger-id")
	trigger.Ref.Conv = conv
	trigger.Time = reply.Time.Add(time.Minute)
	trigger.ReplyTo = &reply.Ref
	trigger.Forwarded = []surface.ForwardedMessage{{Text: marker + "_TRIGGER_FORWARD"}}
	return &interleavedReferenceCall{
		in: ReferenceInput{Trigger: trigger}, fact: referenceAvailable(reply),
		authorized: make(chan struct{}, 1), reading: make(chan struct{}, 1),
		release: make(chan struct{}), done: make(chan interleavedReferenceResult, 1),
	}
}

func (c *interleavedReferenceCall) start(ctx context.Context, refusal error, readFact ReferenceFact) {
	go func() {
		// Only this goroutine writes callback traces; done transfers ownership.
		var result interleavedReferenceResult
		resolver := ReferenceResolver{
			Authorize: func(ctx context.Context, ref surface.MessageRef) error {
				result.auth = append(result.auth, ref)
				select {
				case c.authorized <- struct{}{}:
				default:
				}
				if ref != c.fact.Ref {
					return errors.New("authorized another conversation")
				}
				if refusal != nil {
					select {
					case <-c.release:
						return refusal
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			},
			Read: func(ctx context.Context, ref surface.MessageRef) (ReferenceFact, error) {
				result.reads = append(result.reads, ref)
				select {
				case c.reading <- struct{}{}:
				default:
				}
				if ref != c.fact.Ref {
					return ReferenceFact{}, errors.New("read another conversation")
				}
				select {
				case <-c.release:
					return readFact, nil
				case <-ctx.Done():
					return ReferenceFact{}, ctx.Err()
				}
			},
		}
		result.records, result.err = ResolveMessageReferenceRecords(ctx, c.in, resolver)
		c.done <- result
	}()
}

func awaitInterleavedReference[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-ctx.Done():
		t.Fatalf("reference resolution barrier timed out: %v", ctx.Err())
		var zero T
		return zero
	}
}

func checkInterleavedReferenceTrace(t *testing.T, got interleavedReferenceResult, ref surface.MessageRef, read bool) {
	t.Helper()
	want := []surface.MessageRef{ref}
	if !reflect.DeepEqual(got.auth, want) {
		t.Fatalf("authorization trace = %#v, want %#v", got.auth, want)
	}
	var reads []surface.MessageRef
	if read {
		reads = want
	}
	if !reflect.DeepEqual(got.reads, reads) {
		t.Fatalf("read trace = %#v, want %#v", got.reads, reads)
	}
}

func expectedInterleavedReferenceRecords(call *interleavedReferenceCall) []ReferenceRecord {
	reply, trigger := call.fact.Message, call.in.Trigger
	return []ReferenceRecord{
		{ReferenceEntry: ReferenceEntry{Ref: reply.Ref, Source: ReferenceMessage, ForwardIndex: -1,
			State: ReferenceAvailable, Author: reply.Author, Time: reply.Time, Reply: true,
			TextBudget: ReferenceTextBudget}, Body: reply.Text},
		{ReferenceEntry: ReferenceEntry{Ref: reply.Ref, Source: ReferenceForward, ForwardIndex: 0,
			State: ReferenceAvailable, Time: reply.Time, Outside: true,
			TextBudget: ReferenceTextBudget}, Body: reply.Forwarded[0].Text},
		{ReferenceEntry: ReferenceEntry{Ref: trigger.Ref, Source: ReferenceForward, ForwardIndex: 0,
			State: ReferenceAvailable, Time: trigger.Time, Outside: true,
			TextBudget: ReferenceTextBudget}, Body: trigger.Forwarded[0].Text},
	}
}

func checkInterleavedReferenceRecords(t *testing.T, got interleavedReferenceResult, want []ReferenceRecord) {
	t.Helper()
	if got.err != nil {
		t.Fatal(got.err)
	}
	// Exact equality also excludes every body/author/forward marker of the other call.
	if !reflect.DeepEqual(got.records, want) {
		t.Fatalf("records = %#v, want %#v", got.records, want)
	}
}

func TestReferenceRecordsInterleavedConversations(t *testing.T) {
	for name, convB := range map[string]surface.Conversation{
		"different channel": {Channel: "channel-B", Thread: "thread-A"},
		"different thread":  {Channel: "channel-A", Thread: "thread-B"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, outcome := range []string{"reverse completion", "authorization refused", "canceled", "other callback fact"} {
				t.Run(outcome, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					a := newInterleavedReferenceCall("A", surface.Conversation{Channel: "channel-A", Thread: "thread-A"})
					b := newInterleavedReferenceCall("B", convB)
					// Capture value-only expectations before either callback runs;
					// no production cloning helper participates in this oracle.
					wantA := expectedInterleavedReferenceRecords(a)
					wantB := expectedInterleavedReferenceRecords(b)
					a.start(ctx, nil, a.fact)
					awaitInterleavedReference(t, ctx, a.reading)

					bCtx, cancelB := context.WithCancel(ctx)
					defer cancelB()
					refusal := errors.New("conversation B refused")
					var authErr, wantErr error
					readFact := b.fact
					switch outcome {
					case "authorization refused":
						authErr, wantErr = refusal, refusal
					case "canceled":
						wantErr = context.Canceled
					case "other callback fact":
						// Adversarial normalized fact: same ID, different conversation.
						readFact, wantErr = a.fact, errReferenceRecordSource
					}
					b.start(bCtx, authErr, readFact)
					if authErr != nil {
						awaitInterleavedReference(t, ctx, b.authorized)
					} else {
						awaitInterleavedReference(t, ctx, b.reading)
					}

					// A's clone is complete and its reader is suspended. Mutate only
					// caller-owned input, before releasing that reader; no concurrent
					// writes to a callback fact or an operation-owned snapshot occur.
					a.in.Trigger.Forwarded[0].Text = "B_CALLER_SUBSTITUTE"
					if outcome == "canceled" {
						cancelB()
					} else {
						close(b.release)
					}
					gotB := awaitInterleavedReference(t, ctx, b.done)
					checkInterleavedReferenceTrace(t, gotB, b.fact.Ref, authErr == nil)
					if wantErr != nil {
						if !errors.Is(gotB.err, wantErr) || gotB.records != nil {
							t.Fatalf("refused B = %#v, %v; want no records and %v", gotB.records, gotB.err, wantErr)
						}
					} else {
						checkInterleavedReferenceRecords(t, gotB, wantB)
					}
					select {
					case got := <-a.done:
						t.Fatalf("A finished before its read barrier was released: %#v", got)
					default:
					}
					close(a.release)
					gotA := awaitInterleavedReference(t, ctx, a.done)
					checkInterleavedReferenceTrace(t, gotA, a.fact.Ref, true)
					checkInterleavedReferenceRecords(t, gotA, wantA)
				})
			}
		})
	}
}
