package slack

import (
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized conversations and callbacks, not service payloads.
// synctest barriers prove progress without timing sleeps and detect workers
// left blocked at the end of each bubble.
func dispatchResult(t *testing.T, result <-chan error, want error) {
	t.Helper()
	select {
	case got, ok := <-result:
		if !ok || !errors.Is(got, want) {
			t.Fatalf("result = %v, open = %v; want %v", got, ok, want)
		}
	default:
		t.Fatal("missing dispatch result")
	}
	select {
	case _, ok := <-result:
		if ok {
			t.Fatal("more than one result")
		}
	default:
		t.Fatal("result channel not closed")
	}
}

func dispatchStillRunning(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
		t.Fatal("queue finished while a callback was blocked")
	default:
	}
}

func TestDispatchQueueOrderingAndIndependentProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(6)
		defer q.cancel()
		conv := surface.Conversation{Channel: "channel", Thread: "thread"}
		release := make(chan struct{})
		defer close(release)
		var order []int
		var running atomic.Int32
		callback := func(i int, block <-chan struct{}) func() {
			return func() {
				if running.Add(1) != 1 {
					t.Error("concurrent callbacks in one conversation")
				}
				if block != nil {
					<-block
				}
				order = append(order, i)
				running.Add(-1)
			}
		}
		first, err := q.admit(conv, callback(0, release))
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if running.Load() != 1 {
			t.Fatal("first callback did not start")
		}
		results := []<-chan error{first}
		for i := 1; i < 4; i++ {
			result, err := q.admit(conv, callback(i, nil))
			if err != nil {
				t.Fatal(err)
			}
			results = append(results, result)
		}
		// Both fields are part of the key: channel root, another thread, and
		// another channel must not be held by this conversation's callback.
		for _, other := range []surface.Conversation{
			{Channel: "channel"}, {Channel: "channel", Thread: "other"},
			{Channel: "other", Thread: "thread"},
		} {
			called := false
			result, err := q.admit(other, func() { called = true })
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if !called || len(order) != 0 || running.Load() != 1 {
				t.Fatal("independent progress or serialization failed")
			}
			dispatchResult(t, result, nil)
		}
		q.close()
		dispatchStillRunning(t, q.done)
		if result, err := q.admit(conv, func() { t.Error("post-close callback") }); result != nil || err != errDispatchClosed {
			t.Fatalf("post-close admission = %v, %v", result, err)
		}
		// Sending releases the first callback without closing the cleanup channel.
		release <- struct{}{}
		synctest.Wait()
		for _, result := range results {
			dispatchResult(t, result, nil)
		}
		if !reflect.DeepEqual(order, []int{0, 1, 2, 3}) {
			t.Fatalf("completion order = %v", order)
		}
		select {
		case <-q.done:
		default:
			t.Fatal("drained queue did not finish")
		}
		q.close()
	})
}

func TestDispatchQueueCapacityAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		conv := surface.Conversation{Channel: "channel"}
		release := make(chan struct{})
		defer close(release)
		started := false
		first, err := q.admit(conv, func() { started = true; <-release })
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !started {
			t.Fatal("first callback did not start")
		}
		second, err := q.admit(conv, func() { t.Error("canceled callback invoked") })
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []surface.Conversation{conv, {Channel: "other"}} {
			result, err := q.admit(c, func() { t.Error("refused callback invoked") })
			if result != nil || err != errDispatchFull {
				t.Fatalf("full admission = %v, %v", result, err)
			}
		}
		q.close()
		q.cancel()
		q.cancel()
		synctest.Wait()
		dispatchResult(t, second, errDispatchCanceled)
		select {
		case <-first:
			t.Fatal("started callback reported completed or canceled before return")
		default:
		}
		dispatchStillRunning(t, q.done)
		if result, err := q.admit(conv, func() {}); result != nil || err != errDispatchClosed {
			t.Fatalf("post-cancel admission = %v, %v", result, err)
		}
		release <- struct{}{}
		synctest.Wait()
		dispatchResult(t, first, nil)
		select {
		case <-q.done:
		default:
			t.Fatal("canceled queue did not finish after started callback returned")
		}
	})
}

func TestDispatchQueueConcurrentAdmissionAndShutdown(t *testing.T) {
	for _, mode := range []string{"drain", "close race", "cancel race"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const count = 64
				q := newDispatchQueue(count)
				var calls [count]atomic.Int32
				type admission struct {
					id     int
					result <-chan error
					err    error
				}
				admitted := make(chan admission, count)
				start := make(chan struct{})
				for i := range count {
					go func() {
						<-start
						result, err := q.admit(surface.Conversation{Channel: "channel"}, func() { calls[i].Add(1) })
						admitted <- admission{i, result, err}
					}()
				}
				if mode != "drain" {
					go func() {
						<-start
						if mode == "cancel race" {
							q.cancel()
						} else {
							q.close()
						}
					}()
				}
				close(start)
				synctest.Wait()
				if mode == "drain" {
					q.close()
				}
				if len(admitted) != count {
					t.Fatal("admission blocked during shutdown")
				}
				for range count {
					a := <-admitted
					if a.err != nil {
						if mode == "drain" || a.err != errDispatchClosed || a.result != nil || calls[a.id].Load() != 0 {
							t.Fatalf("invalid refusal: %+v", a)
						}
						continue
					}
					want := error(nil)
					if mode == "cancel race" && calls[a.id].Load() == 0 {
						want = errDispatchCanceled
					} else if calls[a.id].Load() != 1 {
						t.Fatal("accepted callback lost or invoked twice")
					}
					dispatchResult(t, a.result, want)
				}
				select {
				case <-q.done:
				default:
					t.Fatal("shutdown leaked a worker")
				}
			})
		})
	}
}

func TestDispatchQueueValidationAndIdleReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(1)
		conv := surface.Conversation{Channel: "channel"}
		for _, input := range []struct {
			conv surface.Conversation
			call func()
		}{{surface.Conversation{}, func() {}}, {surface.Conversation{Thread: "thread"}, func() {}}, {conv, nil}} {
			if result, err := q.admit(input.conv, input.call); result != nil || err != errDispatchInvalid {
				t.Fatalf("invalid admission = %v, %v", result, err)
			}
		}
		for range 3 {
			result, err := q.admit(conv, func() {})
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			dispatchResult(t, result, nil)
			q.mu.Lock()
			idle := len(q.lanes) == 0 && q.pending == 0
			q.mu.Unlock()
			if !idle {
				t.Fatal("idle conversation retained capacity or a worker entry")
			}
		}
		q.close()
		q.close()
		q.cancel()
		select {
		case <-q.done:
		default:
			t.Fatal("empty queue did not close")
		}
	})
}
