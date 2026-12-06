package slack

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// All inputs below are normalized policy evidence, not Slack payloads.
func executorHistory(conv surface.Conversation, key string, ref surface.MessageRef) deliveryHistory {
	h := deliveryHistory{Conv: conv, Key: key, Complete: true}
	if ref.ID != "" {
		h.Candidates = []deliveryCandidate{{Ref: ref, Key: key}}
	}
	return h
}

func TestDeliveryExecutorConcurrentRequestsReuseOnePost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(40)
		defer q.cancel()
		e := &deliveryExecutor{queue: q}
		conv := surface.Conversation{Channel: "channel", Thread: "thread"}
		want := surface.MessageRef{Conv: conv, ID: "message"}
		release := make(chan struct{})
		defer close(release)
		var reads, posts atomic.Int32
		callbacks := deliveryCallbacks{
			history: func(_ context.Context, got surface.Conversation, key string) (deliveryHistory, error) {
				if got != conv || key != "key" {
					t.Error("history identity changed")
				}
				reads.Add(1)
				<-release
				return executorHistory(got, key, surface.MessageRef{}), nil
			},
			post: func(_ context.Context, got surface.Conversation, key string) (deliveryResult, error) {
				posts.Add(1)
				return deliveryResult{Accepted: true, Key: key, Ref: surface.MessageRef{Conv: got, ID: want.ID}}, nil
			},
		}
		finished := make(chan struct{}, 32)
		for range cap(finished) {
			go func() {
				ref, err := e.deliver(context.Background(), conv, "key", callbacks)
				if err != nil || ref != want {
					t.Errorf("delivery = %+v, %v", ref, err)
				}
				finished <- struct{}{}
			}()
		}
		synctest.Wait()
		if reads.Load() != 1 || posts.Load() != 0 || len(finished) != 0 {
			t.Fatal("concurrent requests bypassed an outstanding read")
		}
		// Another thread in the same channel uses a separate lane and identity.
		other := surface.Conversation{Channel: conv.Channel, Thread: "other"}
		otherRef := surface.MessageRef{Conv: other, ID: "other-message"}
		ref, err := e.deliver(context.Background(), other, "key", deliveryCallbacks{
			history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
				return executorHistory(other, "key", otherRef), nil
			},
			post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
				t.Error("matching history caused a post")
				return deliveryResult{}, nil
			},
		})
		if err != nil || ref != otherRef {
			t.Fatalf("independent delivery = %+v, %v", ref, err)
		}
		release <- struct{}{}
		synctest.Wait()
		if reads.Load() != 1 || posts.Load() != 1 || len(finished) != cap(finished) {
			t.Fatalf("reads = %d, posts = %d, finished = %d", reads.Load(), posts.Load(), len(finished))
		}
	})
}

func TestDeliveryExecutorRejectsUncertainHistory(t *testing.T) {
	for _, mode := range []string{"unknown", "wrong conversation", "wrong key", "conflicting matches", "invalid candidate", "failed read"} {
		t.Run(mode, func(t *testing.T) {
			q := newDispatchQueue(2)
			defer q.cancel()
			e := &deliveryExecutor{queue: q}
			conv := surface.Conversation{Channel: "channel"}
			ref := surface.MessageRef{Conv: conv, ID: "existing"}
			history := executorHistory(conv, "key", surface.MessageRef{})
			readErr := errors.New("read failed")
			var injectedErr error
			switch mode {
			case "unknown":
				history.Complete = false
			case "wrong conversation":
				history.Conv.Thread = "other"
			case "wrong key":
				history.Key = "other"
			case "conflicting matches":
				history.Candidates = []deliveryCandidate{{Ref: ref, Key: "key"}, {Ref: ref, Key: "key"}}
			case "invalid candidate":
				history.Candidates = []deliveryCandidate{{Ref: surface.MessageRef{}, Key: "other"}}
			case "failed read":
				injectedErr = readErr
			}
			reads := 0
			callbacks := deliveryCallbacks{
				history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
					reads++
					if reads == 1 {
						return history, injectedErr
					}
					return executorHistory(conv, "key", ref), nil
				},
				post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
					t.Error("uncertain history permitted a post")
					return deliveryResult{}, nil
				},
			}
			got, err := e.deliver(context.Background(), conv, "key", callbacks)
			wantErr := errDeliveryHistory
			if injectedErr != nil {
				wantErr = injectedErr
			}
			if got != (surface.MessageRef{}) || !errors.Is(err, wantErr) {
				t.Fatalf("uncertain history delivery = %+v, %v", got, err)
			}
			got, err = e.deliver(context.Background(), conv, "key", callbacks)
			if err != nil || got != ref || reads != 2 {
				t.Fatalf("later reconciliation = %+v, %v, reads = %d", got, err, reads)
			}
		})
	}
}

func TestDeliveryExecutorLostPostReplyReconcilesBeforeAnotherWrite(t *testing.T) {
	q := newDispatchQueue(2)
	defer q.cancel()
	e := &deliveryExecutor{queue: q}
	conv := surface.Conversation{Channel: "channel"}
	ref := surface.MessageRef{Conv: conv, ID: "accepted-message"}
	lostReply := errors.New("post reply lost")
	var calls []string
	callbacks := deliveryCallbacks{
		history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			calls = append(calls, "read")
			if len(calls) == 1 {
				return executorHistory(conv, "key", surface.MessageRef{}), nil
			}
			return executorHistory(conv, "key", ref), nil
		},
		post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
			calls = append(calls, "post")
			return deliveryResult{Accepted: true, Key: "key", Ref: ref}, lostReply
		},
	}
	got, err := e.deliver(context.Background(), conv, "key", callbacks)
	if got != (surface.MessageRef{}) || !errors.Is(err, lostReply) || !reflect.DeepEqual(calls, []string{"read", "post"}) {
		t.Fatalf("lost reply = %+v, %v, calls = %v", got, err, calls)
	}
	got, err = e.deliver(context.Background(), conv, "key", callbacks)
	if err != nil || got != ref || !reflect.DeepEqual(calls, []string{"read", "post", "read"}) {
		t.Fatalf("recovery = %+v, %v, calls = %v", got, err, calls)
	}
	got, err = e.deliver(context.Background(), conv, "key", callbacks)
	if err != nil || got != ref || len(calls) != 3 {
		t.Fatalf("accepted reference was not reused: %+v, %v, %v", got, err, calls)
	}
}

func TestDeliveryExecutorUnconfirmedPostRequiresReconciliation(t *testing.T) {
	for _, mode := range []string{"not accepted", "wrong key", "wrong conversation", "empty reference"} {
		t.Run(mode, func(t *testing.T) {
			q := newDispatchQueue(2)
			defer q.cancel()
			e := &deliveryExecutor{queue: q}
			conv := surface.Conversation{Channel: "channel"}
			ref := surface.MessageRef{Conv: conv, ID: "message"}
			result := deliveryResult{Accepted: true, Key: "key", Ref: ref}
			switch mode {
			case "not accepted":
				result.Accepted = false
			case "wrong key":
				result.Key = "other"
			case "wrong conversation":
				result.Ref.Conv.Thread = "other"
			case "empty reference":
				result.Ref.ID = ""
			}
			reads, posts := 0, 0
			callbacks := deliveryCallbacks{
				history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
					reads++
					if reads == 1 {
						return executorHistory(conv, "key", surface.MessageRef{}), nil
					}
					return executorHistory(conv, "key", ref), nil
				},
				post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
					posts++
					return result, nil
				},
			}
			got, err := e.deliver(context.Background(), conv, "key", callbacks)
			if got != (surface.MessageRef{}) || err != errDeliveryUncertain || reads != 1 || posts != 1 {
				t.Fatalf("unconfirmed result = %+v, %v; reads=%d posts=%d", got, err, reads, posts)
			}
			got, err = e.deliver(context.Background(), conv, "key", callbacks)
			if err != nil || got != ref || reads != 2 || posts != 1 {
				t.Fatalf("recovery = %+v, %v; reads=%d posts=%d", got, err, reads, posts)
			}
		})
	}
}

func TestDeliveryExecutorTicketsExecuteOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &deliveryExecutor{}
		conv := surface.Conversation{Channel: "channel"}
		plan, err := e.plan(conv, "key")
		if err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		defer close(release)
		reads, posts := 0, 0
		read := func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			reads++
			if reads == 1 {
				<-release
			}
			return executorHistory(conv, "key", surface.MessageRef{}), nil
		}
		var readErr error
		go func() { readErr = e.read(context.Background(), plan.ticket, read) }()
		synctest.Wait()
		copy := *plan.ticket
		for _, ticket := range []*deliveryTicket{plan.ticket, &copy, nil} {
			if err := e.read(context.Background(), ticket, read); err != errDeliveryTicket {
				t.Fatalf("repeated/foreign read = %v", err)
			}
		}
		release <- struct{}{}
		synctest.Wait()
		if readErr != nil || reads != 1 {
			t.Fatalf("read error=%v, calls=%d", readErr, reads)
		}
		if err := e.read(context.Background(), plan.ticket, read); err != errDeliveryTicket {
			t.Fatalf("stale read = %v", err)
		}
		plan, err = e.plan(conv, "key")
		if err != nil || plan.action != deliveryPost {
			t.Fatalf("post plan = %+v, %v", plan, err)
		}
		ref := surface.MessageRef{Conv: conv, ID: "message"}
		post := func(context.Context, surface.Conversation, string) (deliveryResult, error) {
			posts++
			if posts == 1 {
				<-release
			}
			return deliveryResult{Accepted: true, Key: "key", Ref: ref}, nil
		}
		var postErr error
		go func() { _, postErr = e.post(context.Background(), plan.ticket, post) }()
		synctest.Wait()
		if _, err := e.post(context.Background(), plan.ticket, post); err != errDeliveryTicket {
			t.Fatalf("repeated post = %v", err)
		}
		release <- struct{}{}
		synctest.Wait()
		if postErr != nil || posts != 1 {
			t.Fatalf("post error=%v, calls=%d", postErr, posts)
		}
		if _, err := e.post(context.Background(), plan.ticket, post); err != errDeliveryTicket {
			t.Fatalf("stale post = %v", err)
		}
		if len(e.running) != 0 {
			t.Fatal("completed tickets retained")
		}
	})
}

func TestDeliveryExecutorQueueRefusalAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.cancel()
		e := &deliveryExecutor{queue: q}
		conv := surface.Conversation{Channel: "channel"}
		release := make(chan struct{})
		defer close(release)
		first, err := q.admit(conv, func() { <-release })
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		callbacks := deliveryCallbacks{
			history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
				t.Error("canceled/refused history called")
				return deliveryHistory{}, nil
			},
			post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
				t.Error("canceled/refused post called")
				return deliveryResult{}, nil
			},
		}
		var queuedErr error
		go func() { _, queuedErr = e.deliver(context.Background(), conv, "key", callbacks) }()
		synctest.Wait()
		if _, err := e.deliver(context.Background(), conv, "other", callbacks); err != errDispatchFull {
			t.Fatalf("full queue error=%v", err)
		}
		q.cancel()
		synctest.Wait()
		if queuedErr != errDispatchCanceled {
			t.Fatalf("canceled queue error=%v", queuedErr)
		}
		if _, err := e.deliver(context.Background(), conv, "key", callbacks); err != errDispatchClosed {
			t.Fatalf("closed queue error=%v", err)
		}
		release <- struct{}{}
		synctest.Wait()
		dispatchResult(t, first, nil)
	})
}

func TestDeliveryExecutorCancellationReleasesIssuedTicket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.cancel()
		e := &deliveryExecutor{queue: q}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		conv := surface.Conversation{Channel: "channel"}
		ref := surface.MessageRef{Conv: conv, ID: "recovered"}
		reads := 0
		callbacks := deliveryCallbacks{
			history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
				reads++
				if reads == 1 {
					cancel()
					return executorHistory(conv, "key", surface.MessageRef{}), nil
				}
				return executorHistory(conv, "key", ref), nil
			},
			post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
				t.Error("post invoked after cancellation")
				return deliveryResult{}, nil
			},
		}
		if got, err := e.deliver(ctx, conv, "key", callbacks); got != (surface.MessageRef{}) || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled delivery = %+v, %v", got, err)
		}
		synctest.Wait()
		got, err := e.deliver(context.Background(), conv, "key", callbacks)
		if err != nil || got != ref || reads != 2 || len(e.running) != 0 {
			t.Fatalf("recovery = %+v, %v; reads = %d", got, err, reads)
		}
	})
}
