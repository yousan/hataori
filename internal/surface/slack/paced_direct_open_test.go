package slack

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// Inputs are explicitly normalized identities and results, not service
// payloads; admission is controlled by recordingAdmission or a synctest pacer.
// pacedDirectOpenMarker stands in for provider or credential text that a
// callback may carry; no returned error may repeat it.
const pacedDirectOpenMarker = "callback-marker-2699"

var pacedDirectOpenAdmission = pacedAdmissionRecord{method: "conversations.open"}

func assertNoPacedDirectOpenMarker(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), pacedDirectOpenMarker) {
		t.Fatalf("error exposes callback text: %v", err)
	}
}

func TestPacedDirectOpenAdmitsBeforeCallback(t *testing.T) {
	p := &recordingAdmission{}
	var calls []directOpenIdentity
	o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
		calls = append(calls, id)
		if len(p.records) != len(calls) {
			t.Fatalf("callback %d ran after %d admissions", len(calls), len(p.records))
		}
		return confirmedDirect(id, "opaque "+id.Person), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, person := range []string{"alice", "alice", "bob", "alice", "bob"} {
		got, err := o.open(context.Background(), person)
		if err != nil || got != (surface.Conversation{Channel: "opaque " + person}) {
			t.Fatalf("open %s = %+v, %v", person, got, err)
		}
	}
	// Exact confirmed bindings are reused through directOpener: no further
	// callback and no unnecessary admission.
	wantCalls := []directOpenIdentity{{Workspace: "workspace", Person: "alice"}, {Workspace: "workspace", Person: "bob"}}
	wantRecords := []pacedAdmissionRecord{pacedDirectOpenAdmission, pacedDirectOpenAdmission}
	if !reflect.DeepEqual(calls, wantCalls) || !reflect.DeepEqual(p.records, wantRecords) {
		t.Fatalf("calls=%+v admissions=%+v", calls, p.records)
	}
}

func TestPacedDirectOpenWaitsForSharedCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		p.retryAfter("conversations.open", 3*time.Second)
		// Another method's cooldown and post channel intervals do not delay opens.
		p.retryAfter("chat.postMessage", time.Hour)
		start := time.Now()
		var invoked time.Duration
		o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
			invoked = time.Since(start)
			return confirmedDirect(id, "direct"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := o.open(context.Background(), "person"); err != nil {
			t.Fatal(err)
		}
		if invoked != 3*time.Second {
			t.Fatalf("callback ran after %v, want the shared 3s cooldown", invoked)
		}
		if _, err := o.open(context.Background(), "person"); err != nil || time.Since(start) != 3*time.Second {
			t.Fatalf("cached binding waited for admission: %v after %v", err, time.Since(start))
		}
	})
}

func TestPacedDirectOpenRefusedAdmissionInvokesNothing(t *testing.T) {
	refused := errors.New("admission refused")
	t.Run("refused", func(t *testing.T) {
		p := &recordingAdmission{waitError: refused}
		calls := 0
		o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
			calls++
			return confirmedDirect(id, "direct"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := o.open(context.Background(), "person")
		if !errors.Is(err, refused) || got != (surface.Conversation{}) || calls != 0 {
			t.Fatalf("refused admission = %+v, %v; calls=%d", got, err, calls)
		}
		p.waitError = nil
		if got, err := o.open(context.Background(), "person"); err != nil || got.Channel != "direct" || calls != 1 || len(p.records) != 2 {
			t.Fatalf("later explicit open = %+v, %v; calls=%d admissions=%d", got, err, calls, len(p.records))
		}
	})
	t.Run("cancelled while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p := newPacer(time.Second)
			p.retryAfter("conversations.open", time.Minute)
			calls := 0
			o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
				calls++
				return confirmedDirect(id, "direct"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			got, err := o.open(ctx, "person")
			if !errors.Is(err, context.DeadlineExceeded) || got != (surface.Conversation{}) || calls != 0 {
				t.Fatalf("cancelled admission = %+v, %v; calls=%d", got, err, calls)
			}
		})
	})
}

func TestPacedDirectOpenUncertainOutcomeIsNeverRetriedOrCached(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result func(directOpenIdentity) directOpenResult
		err    error
		cancel bool
	}{
		{"error with plausible confirmed result", func(id directOpenIdentity) directOpenResult {
			return confirmedDirect(id, pacedDirectOpenMarker)
		}, errors.New("lost reply " + pacedDirectOpenMarker), false},
		{"transient-looking error", func(directOpenIdentity) directOpenResult { return directOpenResult{} },
			errors.New("rate limited " + pacedDirectOpenMarker), false},
		{"unconfirmed without error", func(id directOpenIdentity) directOpenResult {
			r := confirmedDirect(id, pacedDirectOpenMarker)
			r.Confirmed = false
			return r
		}, nil, false},
		{"cancelled during callback", func(id directOpenIdentity) directOpenResult {
			return confirmedDirect(id, pacedDirectOpenMarker)
		}, errors.New("interrupted " + pacedDirectOpenMarker), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := &recordingAdmission{}
			calls := 0
			o, err := newPacedDirectOpener("workspace", p, func(gotCtx context.Context, id directOpenIdentity) (directOpenResult, error) {
				calls++
				if calls == 1 {
					if gotCtx.Done() == nil {
						t.Error("callback lost its context")
					}
					if tc.cancel {
						cancel()
					}
					return tc.result(id), tc.err
				}
				return confirmedDirect(id, "confirmed"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := o.open(ctx, "person")
			assertNoPacedDirectOpenMarker(t, err)
			if !errors.Is(err, errPacedDirectOpenUncertain) || got != (surface.Conversation{}) {
				t.Fatalf("uncertain open = %+v, %v", got, err)
			}
			if tc.cancel != errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation observability = %v", err)
			}
			// At most once per explicit attempt: no automatic retry.
			if calls != 1 || len(p.records) != 1 {
				t.Fatalf("uncertain open retried: calls=%d admissions=%d", calls, len(p.records))
			}
			got, err = o.open(context.Background(), "person")
			if err != nil || got.Channel != "confirmed" || calls != 2 || len(p.records) != 2 {
				t.Fatalf("uncertain result cached: %+v, %v; calls=%d admissions=%d", got, err, calls, len(p.records))
			}
		})
	}
}

func TestPacedDirectOpenRefusesInexactResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*directOpenResult)
	}{
		{"wrong workspace", func(r *directOpenResult) { r.Identity.Workspace = "other" }},
		{"wrong person", func(r *directOpenResult) { r.Identity.Person = "other" }},
		// The channel ID's form is opaque: one that looks direct proves nothing.
		{"non-direct with direct-looking ID", func(r *directOpenResult) { r.Direct = false; r.Conv.Channel = "D" + pacedDirectOpenMarker }},
		{"thread", func(r *directOpenResult) { r.Conv.Thread = pacedDirectOpenMarker }},
		{"missing conversation", func(r *directOpenResult) { r.Conv.Channel = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &recordingAdmission{}
			calls := 0
			o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
				calls++
				r := confirmedDirect(id, pacedDirectOpenMarker)
				if calls == 1 {
					tc.change(&r)
					return r, nil
				}
				// A non-direct-looking ID is accepted on explicit evidence alone.
				return confirmedDirect(id, "C-opaque"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := o.open(context.Background(), "person")
			assertNoPacedDirectOpenMarker(t, err)
			if err == nil || got != (surface.Conversation{}) || calls != 1 {
				t.Fatalf("inexact result accepted: %+v, %v; calls=%d", got, err, calls)
			}
			got, err = o.open(context.Background(), "person")
			if err != nil || got != (surface.Conversation{Channel: "C-opaque"}) || calls != 2 || len(p.records) != 2 {
				t.Fatalf("inexact result cached: %+v, %v; calls=%d admissions=%d", got, err, calls, len(p.records))
			}
		})
	}
}

func TestPacedDirectOpenConflictCreatesNoBinding(t *testing.T) {
	p := &recordingAdmission{}
	bobCalls := 0
	o, err := newPacedDirectOpener("workspace", p, func(_ context.Context, id directOpenIdentity) (directOpenResult, error) {
		if id.Person == "bob" {
			bobCalls++
			if bobCalls == 1 {
				// Alice's confirmed conversation cannot be rebound to bob.
				return confirmedDirect(id, "alice direct"), nil
			}
			return confirmedDirect(id, "bob direct"), nil
		}
		return confirmedDirect(id, "alice direct"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := o.open(context.Background(), "alice"); err != nil || got.Channel != "alice direct" {
		t.Fatalf("alice = %+v, %v", got, err)
	}
	if got, err := o.open(context.Background(), "bob"); err == nil || got != (surface.Conversation{}) {
		t.Fatalf("conflicting binding accepted: %+v, %v", got, err)
	}
	if got, err := o.open(context.Background(), "bob"); err != nil || got.Channel != "bob direct" || bobCalls != 2 {
		t.Fatalf("conflict cached: %+v, %v; bob calls=%d", got, err, bobCalls)
	}
	if got, err := o.open(context.Background(), "alice"); err != nil || got.Channel != "alice direct" || len(p.records) != 3 {
		t.Fatalf("alice binding changed: %+v, %v; admissions=%d", got, err, len(p.records))
	}
}

func TestPacedDirectOpenValidation(t *testing.T) {
	callback := func(context.Context, directOpenIdentity) (directOpenResult, error) {
		t.Fatal("invalid opener reached callback")
		return directOpenResult{}, nil
	}
	p := &recordingAdmission{}
	if _, err := newPacedDirectOpener("workspace", nil, callback); !errors.Is(err, errPacedInvalid) {
		t.Fatalf("nil admission = %v", err)
	}
	if _, err := newPacedDirectOpener("workspace", p, nil); !errors.Is(err, errPacedInvalid) {
		t.Fatalf("nil callback = %v", err)
	}
	if _, err := newPacedDirectOpener("", p, callback); err == nil {
		t.Fatal("missing workspace accepted")
	}
	o, err := newPacedDirectOpener("workspace", p, callback)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := o.open(context.Background(), ""); err == nil || got != (surface.Conversation{}) || len(p.records) != 0 {
		t.Fatalf("missing person = %+v, %v; admissions=%d", got, err, len(p.records))
	}
}
