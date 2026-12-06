package slack

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// These callbacks supply normalized domain evidence, not service payloads.
func noThreadOpenCallbacks(t *testing.T) deliveryCallbacks {
	t.Helper()
	return deliveryCallbacks{
		history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			t.Error("unexpected history callback")
			return deliveryHistory{}, nil
		},
		post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
			t.Error("unexpected post callback")
			return deliveryResult{}, nil
		},
	}
}

func requireThreadOpenFailure(t *testing.T, conv surface.Conversation, err error) {
	t.Helper()
	if conv != (surface.Conversation{}) || err == nil {
		t.Fatalf("expected no conversation and an error, got %+v, %v", conv, err)
	}
}

func TestThreadOpenExecutorExactRootWithoutDelivery(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		request := threadOpenFixture(threaded)
		e := &threadOpenExecutor{}
		for range 2 {
			got, err := e.open(context.Background(), request, noThreadOpenCallbacks(t))
			want := surface.Conversation{Channel: request.Channel, Thread: request.Binding.Root.Ref.ID}
			if err != nil || got != want {
				t.Fatalf("open = %+v, %v; want %+v", got, err, want)
			}
		}
	}
}

func TestThreadOpenExecutorRejectsInvalidBindingsBeforeCallbacks(t *testing.T) {
	changes := map[string]func(*threadOpenRequest){
		"missing binding": func(r *threadOpenRequest) { r.Binding = nil },
		"wrong trigger":   func(r *threadOpenRequest) { r.Binding.Trigger.Ref.ID = "other" },
		"wrong root":      func(r *threadOpenRequest) { r.Binding.Root.Ref.ID = "other" },
		"reply root":      func(r *threadOpenRequest) { r.Binding.Root.Ref.Conv.Thread = "root" },
		"workspace":       func(r *threadOpenRequest) { r.Binding.Root.Workspace = "other" },
		"channel":         func(r *threadOpenRequest) { r.Trigger.Ref.Conv.Channel = "other" },
		"missing trigger": func(r *threadOpenRequest) { r.Trigger = nil },
		"empty operation": func(r *threadOpenRequest) { r.Operation = "" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			q := newDispatchQueue(2)
			defer q.cancel()
			e := &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
			request := threadOpenFixture(true)
			change(&request)
			got, err := e.open(context.Background(), request, noThreadOpenCallbacks(t))
			requireThreadOpenFailure(t, got, err)
			got, err = e.open(context.Background(), threadOpenControl(), noThreadOpenCallbacks(t))
			requireThreadOpenFailure(t, got, err)
		})
	}
}

func TestThreadOpenExecutorControlReconcilesOrPostsAndBindsIdentity(t *testing.T) {
	for _, existing := range []bool{false, true} {
		q := newDispatchQueue(4)
		defer q.cancel()
		e := &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
		request := threadOpenControl()
		request.Operation = "opaque/operation:with spaces"
		parent := threadOpenReceipt().Parent
		reads, posts := 0, 0
		callbacks := deliveryCallbacks{
			history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
				reads++
				if conv != parent.Conv || key != request.Operation {
					t.Errorf("history identity = %+v, %q", conv, key)
				}
				ref := surface.MessageRef{}
				if existing {
					ref = parent
				}
				return executorHistory(conv, key, ref), nil
			},
			post: func(_ context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
				posts++
				if existing || conv != parent.Conv || key != request.Operation {
					t.Errorf("unexpected post identity = %+v, %q", conv, key)
				}
				return deliveryResult{Accepted: true, Key: key, Ref: parent}, nil
			},
		}
		want := surface.Conversation{Channel: request.Channel, Thread: parent.ID}
		for range 3 {
			got, err := e.open(context.Background(), request, callbacks)
			if err != nil || got != want {
				t.Fatalf("open = %+v, %v", got, err)
			}
		}
		wantPosts := 1
		if existing {
			wantPosts = 0
		}
		if reads != 1 || posts != wantPosts {
			t.Fatalf("reads=%d posts=%d", reads, posts)
		}
		for _, field := range []string{"workspace", "channel", "operation"} {
			changed := request
			switch field {
			case "workspace":
				changed.Workspace = "other"
			case "channel":
				changed.Channel = "other"
			case "operation":
				changed.Operation = "other"
			}
			got, err := e.open(context.Background(), changed, noThreadOpenCallbacks(t))
			requireThreadOpenFailure(t, got, err)
		}
	}
}

func TestThreadOpenExecutorUncertainEvidenceAndExplicitRecovery(t *testing.T) {
	for _, mode := range []string{"incomplete history", "wrong history key", "history reply", "read error", "unaccepted", "wrong post key", "wrong channel", "reply", "empty parent", "post error"} {
		t.Run(mode, func(t *testing.T) {
			q := newDispatchQueue(4)
			defer q.cancel()
			e := &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
			request := threadOpenControl()
			parent := threadOpenReceipt().Parent
			reads, posts := 0, 0
			callbacks := deliveryCallbacks{
				history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
					reads++
					if reads > 1 {
						return executorHistory(conv, key, parent), nil
					}
					h := executorHistory(conv, key, surface.MessageRef{})
					switch mode {
					case "incomplete history":
						h.Complete = false
					case "wrong history key":
						h.Key = "other"
					case "history reply":
						ref := parent
						ref.Conv.Thread = "root"
						h.Candidates = []deliveryCandidate{{Ref: ref, Key: key}}
					case "read error":
						return h, errors.New("read failed")
					}
					return h, nil
				},
				post: func(_ context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
					posts++
					result := deliveryResult{Accepted: true, Key: key, Ref: parent}
					switch mode {
					case "unaccepted":
						result.Accepted = false
					case "wrong post key":
						result.Key = "other"
					case "wrong channel":
						result.Ref.Conv.Channel = "other"
					case "reply":
						result.Ref.Conv.Thread = "root"
					case "empty parent":
						result.Ref.ID = ""
					case "post error":
						return result, errors.New("reply lost")
					default:
						t.Error("invalid history allowed posting")
					}
					return result, nil
				},
			}
			got, err := e.open(context.Background(), request, callbacks)
			requireThreadOpenFailure(t, got, err)
			if reads != 1 || posts > 1 {
				t.Fatalf("automatic retry: reads=%d posts=%d", reads, posts)
			}
			previousPosts := posts
			got, err = e.open(context.Background(), request, callbacks)
			want := surface.Conversation{Channel: request.Channel, Thread: parent.ID}
			if err != nil || got != want || reads != 2 || posts != previousPosts {
				t.Fatalf("explicit recovery = %+v, %v; reads=%d posts=%d", got, err, reads, posts)
			}
		})
	}
}

func TestThreadOpenExecutorSharesDeliverySerialization(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(40)
		defer q.cancel()
		delivery := &deliveryExecutor{queue: q}
		e := &threadOpenExecutor{delivery: delivery}
		request := threadOpenControl()
		parent := threadOpenReceipt().Parent
		release := make(chan struct{})
		var reads, posts atomic.Int32
		callbacks := deliveryCallbacks{
			history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
				reads.Add(1)
				<-release
				return executorHistory(conv, key, surface.MessageRef{}), nil
			},
			post: func(_ context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
				posts.Add(1)
				return deliveryResult{Accepted: true, Key: key, Ref: parent}, nil
			},
		}
		finished := make(chan struct{}, 16)
		for range cap(finished) {
			go func() {
				got, err := e.open(context.Background(), request, callbacks)
				if err != nil || got != (surface.Conversation{Channel: request.Channel, Thread: parent.ID}) {
					t.Errorf("concurrent open = %+v, %v", got, err)
				}
				finished <- struct{}{}
			}()
		}
		synctest.Wait()
		// A separate wrapper for this operation must still use the same delivery
		// lane/receipt; an independent channel must not wait for that lane.
		otherWrapper := &threadOpenExecutor{delivery: delivery}
		go func() {
			_, err := otherWrapper.open(context.Background(), request, callbacks)
			if err != nil {
				t.Errorf("shared executor open: %v", err)
			}
		}()
		synctest.Wait()
		other := &threadOpenExecutor{delivery: delivery}
		otherRequest := request
		otherRequest.Channel = "independent"
		independent := noThreadOpenCallbacks(t)
		independent.history = func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
			return executorHistory(conv, key, surface.MessageRef{Conv: conv, ID: "other-parent"}), nil
		}
		if got, err := other.open(context.Background(), otherRequest, independent); err != nil || got.Thread != "other-parent" {
			t.Fatalf("independent open = %+v, %v", got, err)
		}
		if reads.Load() != 1 || posts.Load() != 0 || len(finished) != 0 {
			t.Fatal("outstanding read was bypassed")
		}
		close(release)
		synctest.Wait()
		if reads.Load() != 1 || posts.Load() != 1 || len(finished) != cap(finished) {
			t.Fatalf("reads=%d posts=%d finished=%d", reads.Load(), posts.Load(), len(finished))
		}
	})
}

func TestThreadOpenExecutorCancellationRetainsLateAcceptance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.cancel()
		e := &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
		request := threadOpenControl()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := e.open(ctx, request, noThreadOpenCallbacks(t))
		requireThreadOpenFailure(t, got, err)
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
		release := make(chan struct{})
		parent := threadOpenReceipt().Parent
		var result surface.Conversation
		var callErr error
		go func() {
			result, callErr = e.open(ctx, request, deliveryCallbacks{
				history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
					return executorHistory(conv, key, surface.MessageRef{}), nil
				},
				post: func(_ context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
					<-release
					return deliveryResult{Accepted: true, Key: key, Ref: parent}, nil
				},
			})
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		requireThreadOpenFailure(t, result, callErr)
		if !errors.Is(callErr, context.Canceled) {
			t.Fatal(callErr)
		}
		close(release)
		synctest.Wait()
		got, err = e.open(context.Background(), request, noThreadOpenCallbacks(t))
		if err != nil || got != (surface.Conversation{Channel: request.Channel, Thread: parent.ID}) {
			t.Fatalf("late acceptance reuse = %+v, %v", got, err)
		}
	})
}

func TestThreadOpenExecutorQueuedCancellationAndRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.cancel()
		e := &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
		request := threadOpenControl()
		release := make(chan struct{})
		_, err := q.admit(surface.Conversation{Channel: request.Channel}, func() { <-release })
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var got surface.Conversation
		var callErr error
		go func() { got, callErr = e.open(ctx, request, noThreadOpenCallbacks(t)) }()
		synctest.Wait()
		full, err := e.open(context.Background(), request, noThreadOpenCallbacks(t))
		requireThreadOpenFailure(t, full, err)
		if err != errDispatchFull {
			t.Fatal(err)
		}
		cancel()
		synctest.Wait()
		requireThreadOpenFailure(t, got, callErr)
		if !errors.Is(callErr, context.Canceled) {
			t.Fatal(callErr)
		}
		close(release)
		synctest.Wait()
		q.close()
		got, err = e.open(context.Background(), request, noThreadOpenCallbacks(t))
		requireThreadOpenFailure(t, got, err)
		if err != errDispatchClosed {
			t.Fatal(err)
		}
	})
}
