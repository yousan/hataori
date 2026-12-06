package slack

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// All inputs here are normalized policy facts, not fabricated Slack payloads.
func confirmedDirect(id directOpenIdentity, channel string) directOpenResult {
	return directOpenResult{Identity: id, Conv: surface.Conversation{Channel: channel}, Direct: true, Confirmed: true}
}

func TestDirectOpenConfirmedBinding(t *testing.T) {
	calls := 0
	o, err := newDirectOpener("workspace", func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
		calls++
		if id != (directOpenIdentity{Workspace: "workspace", Person: "person"}) {
			t.Fatalf("request identity = %+v", id)
		}
		// An opaque ID has no prefix-based direct/channel semantics.
		return confirmedDirect(id, "opaque conversation"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := o.open(context.Background(), "person")
		if err != nil || got != (surface.Conversation{Channel: "opaque conversation"}) {
			t.Fatalf("open = %+v, %v", got, err)
		}
	}
	if calls != 1 {
		t.Fatalf("confirmed binding reopened %d times", calls)
	}
}

func TestDirectOpenRequiresIdentityAndConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*directOpenResult)
		err    error
	}{
		{"missing workspace", func(r *directOpenResult) { r.Identity.Workspace = "" }, nil},
		{"wrong workspace", func(r *directOpenResult) { r.Identity.Workspace = "other" }, nil},
		{"missing person", func(r *directOpenResult) { r.Identity.Person = "" }, nil},
		{"wrong person", func(r *directOpenResult) { r.Identity.Person = "other" }, nil},
		{"missing conversation", func(r *directOpenResult) { r.Conv.Channel = "" }, nil},
		{"channel", func(r *directOpenResult) { r.Direct = false }, nil},
		{"thread", func(r *directOpenResult) { r.Conv.Thread = "root" }, nil},
		{"uncertain", func(r *directOpenResult) { r.Confirmed = false }, nil},
		{"error with plausible conversation", func(*directOpenResult) {}, surface.ErrGone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			o, err := newDirectOpener("workspace", func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
				calls++
				r := confirmedDirect(id, "plausible")
				if calls == 1 {
					tc.change(&r)
					return r, tc.err
				}
				return confirmedDirect(id, "confirmed"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := o.open(context.Background(), "person")
			if err == nil || got != (surface.Conversation{}) || (tc.err != nil && !errors.Is(err, tc.err)) {
				t.Fatalf("invalid result reused: %+v, %v", got, err)
			}
			got, err = o.open(context.Background(), "person")
			if err != nil || got.Channel != "confirmed" || calls != 2 {
				t.Fatalf("invalid result cached: %+v, %v; calls=%d", got, err, calls)
			}
		})
	}
}

func TestDirectOpenConflictingConcurrentResults(t *testing.T) {
	for _, secondChannel := range []string{"first", "different"} {
		t.Run(secondChannel, func(t *testing.T) {
			var calls atomic.Int32
			entered := make(chan struct{}, 2)
			first, second := make(chan struct{}), make(chan struct{})
			o, err := newDirectOpener("workspace", func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
				n := calls.Add(1)
				entered <- struct{}{}
				if n == 1 {
					<-first
					return confirmedDirect(id, "first"), nil
				}
				<-second
				return confirmedDirect(id, secondChannel), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			type outcome struct {
				conv surface.Conversation
				err  error
			}
			results := make(chan outcome, 2)
			launch := func() {
				go func() { c, e := o.open(context.Background(), "person"); results <- outcome{c, e} }()
				<-entered
			}
			launch()
			launch()
			close(first)
			if r := <-results; r.err != nil || r.conv.Channel != "first" {
				t.Fatalf("first = %+v", r)
			}
			close(second)
			r := <-results
			if secondChannel == "different" {
				if r.err == nil || r.conv != (surface.Conversation{}) {
					t.Fatalf("conflicting result accepted: %+v", r)
				}
			} else if r.err != nil || r.conv.Channel != "first" {
				t.Fatalf("identical confirmation refused: %+v", r)
			}
			got, err := o.open(context.Background(), "person")
			if err != nil || got.Channel != "first" || calls.Load() != 2 {
				t.Fatalf("confirmed binding replaced: %+v, %v", got, err)
			}
		})
	}
}

func TestDirectOpenConversationCannotBeRebound(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		var calls atomic.Int32
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		o, err := newDirectOpener("workspace", func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
			calls.Add(1)
			if concurrent {
				entered <- struct{}{}
				<-release
			}
			return confirmedDirect(id, "same conversation"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var successes atomic.Int32
		var wg sync.WaitGroup
		for _, person := range []string{"alice", "bob"} {
			wg.Add(1)
			open := func() {
				defer wg.Done()
				got, err := o.open(context.Background(), person)
				if err == nil {
					if got.Channel != "same conversation" {
						t.Errorf("unexpected conversation: %+v", got)
					}
					successes.Add(1)
				} else if got != (surface.Conversation{}) {
					t.Errorf("failure returned reusable conversation: %+v", got)
				}
			}
			if concurrent {
				go open()
				<-entered
			} else {
				open()
			}
		}
		close(release)
		wg.Wait()
		if successes.Load() != 1 || calls.Load() != 2 {
			t.Fatalf("conversation rebound: successes=%d calls=%d", successes.Load(), calls.Load())
		}
	}
}

func TestDirectOpenConcurrentIdentities(t *testing.T) {
	var wg sync.WaitGroup
	for _, workspace := range []string{"workspace-a", "workspace-b"} {
		o, err := newDirectOpener(workspace, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
			return confirmedDirect(id, id.Workspace+"/"+id.Person), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, person := range []string{"alice", "bob"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := o.open(context.Background(), person)
				if err != nil || got.Channel != workspace+"/"+person || got.Thread != "" {
					t.Errorf("identity crossed: %s/%s: %+v, %v", workspace, person, got, err)
				}
			}()
		}
	}
	wg.Wait()
}

func TestDirectOpenCancellationAndValidation(t *testing.T) {
	for _, when := range []string{"before", "during", "cached"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			o, err := newDirectOpener("workspace", func(gotCtx context.Context, id directOpenIdentity) (directOpenResult, error) {
				calls++
				if when == "during" && calls == 1 {
					if gotCtx != ctx {
						t.Fatal("callback lost context")
					}
					cancel()
				}
				return confirmedDirect(id, "direct"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if when == "cached" {
				if _, err := o.open(context.Background(), "person"); err != nil {
					t.Fatal(err)
				}
			}
			if when != "during" {
				cancel()
			}
			got, err := o.open(ctx, "person")
			if !errors.Is(err, context.Canceled) || got != (surface.Conversation{}) || (when == "before" && calls != 0) {
				t.Fatalf("cancelled open = %+v, %v; calls=%d", got, err, calls)
			}
			if when == "during" {
				if _, err := o.open(context.Background(), "person"); err != nil || calls != 2 {
					t.Fatalf("cancelled result cached: %v; calls=%d", err, calls)
				}
			}
		})
	}
	if _, err := newDirectOpener("workspace", nil); err == nil {
		t.Fatal("nil callback accepted")
	}
	callback := func(context.Context, directOpenIdentity) (directOpenResult, error) {
		t.Fatal("invalid request reached callback")
		return directOpenResult{}, nil
	}
	if _, err := newDirectOpener("", callback); err == nil {
		t.Fatal("missing workspace accepted")
	}
	o, err := newDirectOpener("workspace", callback)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := o.open(context.Background(), ""); err == nil || got != (surface.Conversation{}) {
		t.Fatalf("missing person = %+v, %v", got, err)
	}
	for _, unconfigured := range []*directOpener{{callback: callback}, {workspace: "workspace"}, {}} {
		if got, err := unconfigured.open(context.Background(), "person"); err == nil || got != (surface.Conversation{}) {
			t.Fatalf("unconfigured opener = %+v, %v", got, err)
		}
	}
}
