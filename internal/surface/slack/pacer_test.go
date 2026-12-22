package slack

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// These tests supply scheduling inputs, not service payloads. All sleeps and
// timers below run on synctest's virtual clock; Wait establishes quiescence.
func TestPacerChannels(t *testing.T) {
	for _, interval := range []time.Duration{time.Second, 2 * time.Second} {
		t.Run(interval.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPacer(interval)
				start := time.Now()
				calls := make(chan time.Time, 4)
				for range cap(calls) {
					go func() {
						if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
							t.Error(err)
							return
						}
						calls <- time.Now()
					}()
				}
				synctest.Wait()
				if len(calls) != 1 {
					t.Fatalf("initial calls = %d, want 1", len(calls))
				}
				if err := p.wait(t.Context(), "channel-b", "post"); err != nil {
					t.Fatal(err)
				}
				if !time.Now().Equal(start) {
					t.Fatal("independent channel waited")
				}
				for i := range cap(calls) {
					if i > 0 {
						time.Sleep(interval - time.Nanosecond)
						synctest.Wait()
						if len(calls) != 0 {
							t.Fatal("post admitted before channel deadline")
						}
						time.Sleep(time.Nanosecond)
						synctest.Wait()
					}
					select {
					case got := <-calls:
						if want := start.Add(time.Duration(i) * interval); !got.Equal(want) {
							t.Fatalf("admitted at %v, want %v", got, want)
						}
					default:
						t.Fatal("no post at channel deadline")
					}
				}
			})
		})
	}
}

func TestPacerMethodRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		start := time.Now()
		p.retryAfter("update", 2*time.Second)
		calls := make(chan time.Time, 3)
		for range cap(calls) {
			go func() {
				if err := p.wait(t.Context(), "", "update"); err != nil {
					t.Error(err)
					return
				}
				calls <- time.Now()
			}()
		}
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("method delay was ignored")
		}
		if err := p.wait(t.Context(), "", "delete"); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(start) {
			t.Fatal("unrelated method waited")
		}
		time.Sleep(time.Second)
		// Extend an existing wait; a concurrent shorter response cannot undo it.
		go p.retryAfter("update", 4*time.Second)
		go p.retryAfter("update", time.Second)
		synctest.Wait()
		// Force the shorter response last too, regardless of goroutine order.
		p.retryAfter("update", time.Second)
		p.retryAfter("update", 0)
		p.retryAfter("update", -time.Second)
		time.Sleep(time.Second)
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("waiters ignored extended retry deadline")
		}
		time.Sleep(3*time.Second - time.Nanosecond)
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("method admitted before retry deadline")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(calls) != cap(calls) {
			t.Fatalf("admissions = %d, want %d", len(calls), cap(calls))
		}
		for range cap(calls) {
			if got := <-calls; !got.Equal(start.Add(5 * time.Second)) {
				t.Fatalf("wrong retry admission time: %v", got)
			}
		}
		// A new response after retry establishes a new delay from receipt time.
		p.retryAfter("update", 2*time.Second)
		if err := p.wait(t.Context(), "", "update"); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(start.Add(7 * time.Second)) {
			t.Fatal("second retry ignored")
		}
	})
}

func TestPacerPostRetryComposition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		start := time.Now()
		if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
			t.Fatal(err)
		}
		calls := make(chan time.Time, 2)
		go func() {
			if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
				t.Error(err)
				return
			}
			calls <- time.Now()
		}()
		synctest.Wait()
		// Publish Retry-After while a caller is already waiting for its channel.
		p.retryAfter("post", 3*time.Second)
		go func() {
			if err := p.wait(t.Context(), "channel-b", "post"); err != nil {
				t.Error(err)
				return
			}
			calls <- time.Now()
		}()
		time.Sleep(3*time.Second - time.Nanosecond)
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("post escaped method delay")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(calls) != 2 {
			t.Fatal("independent channels did not resume together")
		}
		for range 2 {
			if got := <-calls; !got.Equal(start.Add(3 * time.Second)) {
				t.Fatalf("wrong post retry time: %v", got)
			}
		}
		// A shorter method delay cannot bypass the interval after admission.
		p.retryAfter("post", time.Millisecond)
		if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(start.Add(4 * time.Second)) {
			t.Fatal("channel interval lost after retry")
		}
	})
}

func TestPacerCancellation(t *testing.T) {
	for _, methodDelay := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := newPacer(time.Second)
			start := time.Now()
			if methodDelay {
				p.retryAfter("post", time.Second)
			} else if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 3)
			calls := make(chan struct{}, 3)
			for range cap(done) {
				go func() {
					err := p.wait(ctx, "channel-a", "post")
					if err == nil {
						calls <- struct{}{}
					}
					done <- err
				}()
			}
			synctest.Wait()
			cancel()
			synctest.Wait()
			if len(done) != cap(done) || len(calls) != 0 || !time.Now().Equal(start) {
				t.Fatal("cancellation did not release all waiters without calls")
			}
			for range cap(done) {
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("wait error = %v", err)
				}
			}
			time.Sleep(time.Second)
			// Even an otherwise immediately admissible canceled call is refused.
			if err := p.wait(ctx, "channel-a", "post"); !errors.Is(err, context.Canceled) {
				t.Fatalf("pre-canceled wait = %v", err)
			}
			if err := p.wait(t.Context(), "channel-a", "post"); err != nil {
				t.Fatal(err)
			}
			if !time.Now().Equal(start.Add(time.Second)) {
				t.Fatal("canceled waits consumed future channel slots")
			}
		})
	}
}
