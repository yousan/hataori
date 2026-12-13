package supervisor

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

// These fixtures are normalized trusted callback facts, not service captures.
type admissionFixture struct {
	press     heldReleasePress
	state     heldFreshnessState
	authority heldReleaseAuthority
	display   heldReleaseDisplay
	observed  heldContentObservation
	inside    bool
	trace     []string
	consumed  int
	fail      string
}

func newAdmissionFixture() *admissionFixture {
	r := heldContentRequest{"request", 2, "scope", "notes/file", versionOf("shown")}
	return &admissionFixture{
		press:     heldReleasePress{"person", true, r},
		state:     heldFreshnessState{Current: r},
		authority: heldReleaseAuthority{"person", r.Scope, true, true},
		display:   heldReleaseDisplay{r, true},
		observed:  heldContentObservation{r.Scope, r.Path, r.DisplayedHash},
	}
}

func (f *admissionFixture) callbacks(t *testing.T) heldReleaseAdmission {
	t.Helper()
	step := func(name string) error {
		t.Helper()
		if !f.inside {
			t.Errorf("%s outside serialization", name)
			return errors.New("outside serialization")
		}
		f.trace = append(f.trace, name)
		if f.fail == name {
			return errors.New("injected " + name + " failure")
		}
		return nil
	}
	return heldReleaseAdmission{
		Serialize: func(body func() error) error {
			f.trace = append(f.trace, "enter")
			f.inside = true
			defer func() { f.inside = false; f.trace = append(f.trace, "exit") }()
			return body()
		},
		Load: func(r heldContentRequest) (heldFreshnessState, error) {
			if r != f.press.Request {
				t.Error("load substituted request")
			}
			return f.state, step("load")
		},
		Authorize: func(p heldReleasePress) (heldReleaseAuthority, error) {
			if p != f.press {
				t.Error("authorization substituted press")
			}
			return f.authority, step("authorize")
		},
		Display: func(r heldContentRequest) (heldReleaseDisplay, error) {
			if r != f.press.Request {
				t.Error("display substituted request")
			}
			return f.display, step("display")
		},
		Observe: func(r heldContentRequest) (heldContentObservation, error) {
			if r != f.press.Request {
				t.Error("observation substituted request")
			}
			return f.observed, step("observe")
		},
		Consume: func(next heldFreshnessState) error {
			f.consumed++
			if err := step("consume"); err != nil {
				return err
			}
			want := heldFreshnessState{Current: f.state.Current, Consumed: append(append([]heldContentRequest(nil), f.state.Consumed...), f.press.Request)}
			if !reflect.DeepEqual(next, want) {
				t.Error("consume did not receive exact next history")
			}
			f.state = next
			return nil
		},
	}
}

func TestHeldReleaseAdmissionExactAndReplay(t *testing.T) {
	f := newAdmissionFixture()
	callbacks := f.callbacks(t)
	got, err := admitHeldReleaseRequest(f.press, callbacks)
	if err != nil || got != heldContentFresh || f.consumed != 1 {
		t.Fatalf("admission = %s, %v; consumed %d", got, err, f.consumed)
	}
	want := []string{"enter", "load", "authorize", "display", "observe", "consume", "exit"}
	if !reflect.DeepEqual(f.trace, want) {
		t.Fatalf("callback order = %v, want %v", f.trace, want)
	}
	got, err = admitHeldReleaseRequest(f.press, callbacks)
	if err != nil || got != heldContentReplay || f.consumed != 1 {
		t.Fatalf("replay = %s, %v; consumed %d", got, err, f.consumed)
	}
}

func TestHeldReleaseAdmissionRefusals(t *testing.T) {
	tests := []struct {
		name   string
		change func(*admissionFixture)
	}{
		{"implicit", func(f *admissionFixture) { f.press.Explicit = false }},
		{"no actor", func(f *admissionFixture) { f.press.Actor = "" }},
		{"guest", func(f *admissionFixture) { f.authority.MayRelease = false }},
		{"bot", func(f *admissionFixture) { f.authority.Human = false }},
		{"supervisor", func(f *admissionFixture) {
			f.authority.Human = false
			f.press.Actor = "supervisor"
			f.authority.Actor = "supervisor"
		}},
		{"revoked", func(f *admissionFixture) { f.authority = heldReleaseAuthority{} }},
		{"other actor", func(f *admissionFixture) { f.authority.Actor = "other" }},
		{"cross scope authority", func(f *admissionFixture) { f.authority.Scope = "other" }},
		{"id", func(f *admissionFixture) { f.press.Request.ID = "other" }},
		{"zero revision", func(f *admissionFixture) { f.press.Request.Revision = 0 }},
		{"old revision", func(f *admissionFixture) { f.press.Request.Revision-- }},
		{"future revision", func(f *admissionFixture) { f.press.Request.Revision++ }},
		{"scope", func(f *admissionFixture) { f.press.Request.Scope = "other" }},
		{"path", func(f *admissionFixture) { f.press.Request.Path = "notes/other" }},
		{"hash", func(f *admissionFixture) { f.press.Request.DisplayedHash = versionOf("other") }},
		{"invalid state", func(f *admissionFixture) { f.state.Current.ID = "" }},
		{"invalid history", func(f *admissionFixture) { f.state.Consumed = []heldContentRequest{{}} }},
		{"failed literal attestation", func(f *admissionFixture) { f.display.CompleteLiteral = false }},
		{"substituted display id", func(f *admissionFixture) { f.display.Request.ID = "other" }},
		{"current filled revision", func(f *admissionFixture) { f.display.Request.Revision-- }},
		{"substituted display scope", func(f *admissionFixture) { f.display.Request.Scope = "other" }},
		{"substituted display path", func(f *admissionFixture) { f.display.Request.Path = "notes/other" }},
		{"substituted display hash", func(f *admissionFixture) { f.display.Request.DisplayedHash = versionOf("other") }},
		{"observed scope", func(f *admissionFixture) { f.observed.Scope = "other" }},
		{"observed path", func(f *admissionFixture) { f.observed.Path = "notes/other" }},
		{"changed content", func(f *admissionFixture) { f.observed.Hash = versionOf("changed") }},
		{"unknown content", func(f *admissionFixture) { f.observed.Hash = "" }},
		{"replay", func(f *admissionFixture) { f.state.Consumed = []heldContentRequest{f.press.Request} }},
		{"superseded replay", func(f *admissionFixture) {
			f.state.Consumed = []heldContentRequest{f.press.Request}
			f.state.Current.Revision++
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAdmissionFixture()
			tt.change(f)
			before := f.state
			got, err := admitHeldReleaseRequest(f.press, f.callbacks(t))
			if err != nil || got == heldContentFresh || f.consumed != 0 || !reflect.DeepEqual(f.state, before) {
				t.Fatalf("unsafe admission = %s, %v; consumed %d", got, err, f.consumed)
			}
		})
	}
}

func TestHeldReleaseAdmissionCallbackFailures(t *testing.T) {
	for _, name := range []string{"load", "authorize", "display", "observe", "consume"} {
		t.Run(name, func(t *testing.T) {
			f := newAdmissionFixture()
			f.fail = name
			got, err := admitHeldReleaseRequest(f.press, f.callbacks(t))
			if got != heldContentRefused || err == nil || name != "consume" && f.consumed != 0 {
				t.Fatalf("failure = %s, %v; consumed %d", got, err, f.consumed)
			}
			if len(f.state.Consumed) != 0 {
				t.Fatal("failed callback changed retained history")
			}
		})
	}
	for _, name := range []string{"serialize", "load", "authorize", "display", "observe", "consume"} {
		t.Run("missing "+name, func(t *testing.T) {
			f := newAdmissionFixture()
			c := f.callbacks(t)
			switch name {
			case "serialize":
				c.Serialize = nil
			case "load":
				c.Load = nil
			case "authorize":
				c.Authorize = nil
			case "display":
				c.Display = nil
			case "observe":
				c.Observe = nil
			case "consume":
				c.Consume = nil
			}
			got, err := admitHeldReleaseRequest(f.press, c)
			if got != heldContentRefused || err == nil || len(f.trace) != 0 {
				t.Fatalf("missing callback = %s, %v; trace %v", got, err, f.trace)
			}
		})
	}
}

func TestHeldReleaseAdmissionSerializationContract(t *testing.T) {
	for _, name := range []string{"skipped", "failed", "repeated", "error after body"} {
		t.Run(name, func(t *testing.T) {
			f := newAdmissionFixture()
			c := f.callbacks(t)
			c.Serialize = func(body func() error) error {
				f.inside = true
				defer func() { f.inside = false }()
				switch name {
				case "skipped":
					return nil
				case "failed":
					return errors.New("lock failed")
				case "repeated":
					_ = body()
					_ = body() // Even a swallowed duplicate error must not admit.
					return nil
				default:
					_ = body()
					return errors.New("transaction outcome uncertain")
				}
			}
			got, err := admitHeldReleaseRequest(f.press, c)
			if got != heldContentRefused || err == nil || f.consumed > 1 {
				t.Fatalf("bad serializer = %s, %v; consumed %d", got, err, f.consumed)
			}
		})
	}
}

func TestHeldReleaseAdmissionConcurrentRevoke(t *testing.T) {
	f := newAdmissionFixture()
	c := f.callbacks(t)
	var mu sync.Mutex
	entered := make(chan struct{})
	c.Serialize = func(body func() error) error {
		close(entered)
		mu.Lock()
		defer mu.Unlock()
		f.inside = true
		defer func() { f.inside = false }()
		return body()
	}
	// Revoke wins the shared boundary while the press is waiting to enter.
	mu.Lock()
	done := make(chan struct{})
	var got heldFreshnessResult
	var err error
	go func() { defer close(done); got, err = admitHeldReleaseRequest(f.press, c) }()
	<-entered
	f.authority.MayRelease = false
	mu.Unlock()
	<-done
	if err != nil || got != heldContentRefused || f.consumed != 0 {
		t.Fatalf("revoked press = %s, %v; consumed %d", got, err, f.consumed)
	}
}

func TestHeldReleaseAdmissionConcurrentReplay(t *testing.T) {
	f := newAdmissionFixture()
	c := f.callbacks(t)
	var mu sync.Mutex
	entered := make(chan struct{}, 2)
	c.Serialize = func(body func() error) error {
		entered <- struct{}{}
		mu.Lock()
		defer mu.Unlock()
		f.inside = true
		defer func() { f.inside = false }()
		return body()
	}
	type outcome struct {
		result heldFreshnessResult
		err    error
	}
	out := make(chan outcome, 2)
	mu.Lock()
	for range 2 {
		go func() { r, err := admitHeldReleaseRequest(f.press, c); out <- outcome{r, err} }()
	}
	<-entered
	<-entered
	mu.Unlock()
	results := make(map[heldFreshnessResult]int)
	for range 2 {
		r := <-out
		if r.err != nil {
			t.Fatal(r.err)
		}
		results[r.result]++
	}
	if results[heldContentFresh] != 1 || results[heldContentReplay] != 1 || f.consumed != 1 || len(f.state.Consumed) != 1 {
		t.Fatalf("concurrent results = %v; consumed %d", results, f.consumed)
	}
}

func TestHeldReleaseAdmissionRevokeWaitsForConsumption(t *testing.T) {
	f := newAdmissionFixture()
	c := f.callbacks(t)
	var mu sync.Mutex
	c.Serialize = func(body func() error) error {
		mu.Lock()
		defer mu.Unlock()
		f.inside = true
		defer func() { f.inside = false }()
		return body()
	}
	authorized := make(chan struct{})
	revoking := make(chan struct{})
	revoked := make(chan struct{})
	authorize := c.Authorize
	c.Authorize = func(p heldReleasePress) (heldReleaseAuthority, error) {
		a, err := authorize(p)
		close(authorized)
		<-revoking
		return a, err
	}
	go func() {
		<-authorized
		close(revoking)
		mu.Lock()
		f.authority.MayRelease = false
		mu.Unlock()
		close(revoked)
	}()
	consume := c.Consume
	c.Consume = func(next heldFreshnessState) error {
		// The shared boundary must still be held after authorization/observation.
		if mu.TryLock() {
			mu.Unlock()
			t.Error("serialization ended before consumption")
		}
		select {
		case <-revoked:
			t.Error("revocation interleaved between authorization and consumption")
		default:
		}
		return consume(next)
	}
	got, err := admitHeldReleaseRequest(f.press, c)
	<-revoked
	if err != nil || got != heldContentFresh || f.consumed != 1 {
		t.Fatalf("winning press = %s, %v; consumed %d", got, err, f.consumed)
	}
	// A replacement request after the revoke cannot reuse the earlier authority.
	f.press.Request.Revision++
	f.state.Current = f.press.Request
	f.display.Request = f.press.Request
	c.Authorize = authorize
	got, err = admitHeldReleaseRequest(f.press, c)
	if err != nil || got != heldContentRefused || f.consumed != 1 {
		t.Fatalf("press after revoke = %s, %v; consumed %d", got, err, f.consumed)
	}
}
