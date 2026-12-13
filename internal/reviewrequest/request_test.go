package reviewrequest

import (
	"reflect"
	"testing"
)

func readyFacts() Facts {
	return Facts{Binding: Binding{Head: "head-a", Vendor: VendorB, Revision: 1}, Fresh: true, Ready: true, SameRepository: true, SecretAvailable: true}
}
func requestFor(f Facts) Request { return Request{ID: "request-a", Binding: f.Binding, Event: Ready} }

func TestRequestEligibility(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Facts, *Request)
	}{
		{"unknown vendor", func(f *Facts, r *Request) { f.Binding.Vendor = ""; r.Binding = f.Binding }},
		{"unsupported vendor", func(f *Facts, r *Request) { f.Binding.Vendor = "other"; r.Binding = f.Binding }},
		{"missing head", func(f *Facts, r *Request) { f.Binding.Head = ""; r.Binding = f.Binding }},
		{"missing revision", func(f *Facts, r *Request) { f.Binding.Revision = 0; r.Binding = f.Binding }},
		{"stale binding", func(f *Facts, r *Request) { f.Fresh = false }},
		{"draft or unknown readiness", func(f *Facts, r *Request) { f.Ready = false }},
		{"fork or unknown origin", func(f *Facts, r *Request) { f.SameRepository = false }},
		{"unavailable secret", func(f *Facts, r *Request) { f.SecretAvailable = false }},
		{"changed head", func(f *Facts, r *Request) { f.Binding.Head = "head-b" }},
		{"changed author", func(f *Facts, r *Request) { f.Binding.Vendor = VendorA }},
		{"changed binding revision", func(f *Facts, r *Request) { f.Binding.Revision++ }},
		{"push event", func(f *Facts, r *Request) { r.Event = "push" }},
		{"unknown event", func(f *Facts, r *Request) { r.Event = "" }},
		{"missing identity", func(f *Facts, r *Request) { r.ID = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFacts()
			r := requestFor(f)
			tt.change(&f, &r)
			s, d := ReduceRequest(State{}, f, r)
			if d.Intent != nil || d.Accepted || len(s.Receipts) != 0 || d.Reason == "" {
				t.Fatalf("did not refuse: %+v %+v", s, d)
			}
		})
	}
	for _, tt := range []struct {
		vendor Vendor
		route  Route
		secret bool
	}{
		{VendorA, ReviewB, false},
		{VendorB, ReviewA, true},
	} {
		for _, event := range []Event{Ready, ControlledRerequest} {
			t.Run(string(tt.vendor)+"/"+string(event), func(t *testing.T) {
				f := readyFacts()
				f.Binding.Vendor = tt.vendor
				f.SecretAvailable = tt.secret
				r := requestFor(f)
				r.Event = event
				s, d := ReduceRequest(State{}, f, r)
				want := Receipt{Request: r, Route: tt.route, Outcome: Pending}
				if d.Intent == nil || *d.Intent != want || d.Accepted || d.Replay ||
					!reflect.DeepEqual(s.Receipts, []Receipt{want}) {
					t.Fatalf("eligible route: %+v %+v; want %+v", s, d, want)
				}
			})
		}
	}
}

func TestReplayRetryAndChangedHead(t *testing.T) {
	f := readyFacts()
	r := requestFor(f)
	s, _ := ReduceRequest(State{}, f, r)
	for _, id := range []string{r.ID, "racing-id"} {
		again := r
		again.ID = id
		next, d := ReduceRequest(s, f, again)
		if !d.Replay || d.Intent != nil || !reflect.DeepEqual(s.Receipts, next.Receipts) {
			t.Fatal("duplicate intent", d)
		}
	}
	conflict := r
	conflict.Event = ControlledRerequest
	if _, d := ReduceRequest(s, f, conflict); d.Replay || d.Reason == "" {
		t.Fatal("identity collision accepted")
	}
	result := s.Receipts[0]
	result.Outcome = Failed
	failed, d := ReduceResult(s, f, result)
	if d.Intent != nil || d.Accepted {
		t.Fatal("failure became fallback/success")
	}
	retry := r
	retry.ID = "retry"
	if _, d := ReduceRequest(failed, f, retry); d.Intent != nil {
		t.Fatal("ready retry accepted")
	}
	retry.Event = ControlledRerequest
	next, d := ReduceRequest(failed, f, retry)
	if d.Intent == nil || len(next.Receipts) != 2 || failed.Receipts[0].Outcome != Failed {
		t.Fatal("controlled retry refused or input mutated")
	}
	f.Binding.Head = "head-b"
	newHead := requestFor(f)
	newHead.ID = "new-head"
	if _, d := ReduceRequest(s, f, newHead); d.Intent == nil {
		t.Fatal("new head suppressed")
	}
	if _, d := ReduceRequest(s, f, r); d.Intent != nil {
		t.Fatal("stale request accepted")
	}
}

func TestResultEligibilityAndQuota(t *testing.T) {
	f := readyFacts()
	r := requestFor(f)
	s, _ := ReduceRequest(State{}, f, r)
	success := s.Receipts[0]
	success.Outcome = Succeeded
	for _, change := range []func(*Facts, *Receipt){
		func(f *Facts, r *Receipt) { f.Binding.Head = "head-b" }, func(f *Facts, r *Receipt) { f.Binding.Revision++ }, func(f *Facts, r *Receipt) { f.Binding.Vendor = VendorA },
		func(f *Facts, r *Receipt) { f.Fresh = false }, func(f *Facts, r *Receipt) { f.Ready = false }, func(f *Facts, r *Receipt) { f.SameRepository = false }, func(f *Facts, r *Receipt) { f.SecretAvailable = false },
		func(f *Facts, r *Receipt) { r.Request.ID = "unknown" }, func(f *Facts, r *Receipt) { r.Route = ReviewB }, func(f *Facts, r *Receipt) { r.Outcome = Pending }, func(f *Facts, r *Receipt) { r.Outcome = "error" },
	} {
		badFacts := f
		badResult := success
		change(&badFacts, &badResult)
		next, d := ReduceResult(s, badFacts, badResult)
		if d.Accepted || d.Intent != nil || !reflect.DeepEqual(next, s) {
			t.Fatalf("bad result accepted: %+v %+v", badFacts, badResult)
		}
	}
	done, d := ReduceResult(s, f, success)
	if !d.Accepted || s.Receipts[0].Outcome != Pending {
		t.Fatal("success missing or input mutated")
	}
	if _, d := ReduceResult(done, f, success); !d.Replay || d.Accepted {
		t.Fatal("success replay counted twice")
	}
	if _, d := ReduceRequest(done, f, Request{ID: "extra", Binding: f.Binding, Event: ControlledRerequest}); !d.Replay {
		t.Fatal("successful head reviewed again")
	}
	quota := success
	quota.Outcome = QuotaExhausted
	fallback, d := ReduceResult(s, f, quota)
	if d.Intent == nil || d.Intent.Route != IndependentSameVendor || d.Accepted {
		t.Fatal("quota fallback missing")
	}
	if _, d := ReduceResult(fallback, f, quota); !d.Replay || d.Intent != nil {
		t.Fatal("duplicate fallback")
	}
	fallbackResult := *derefLast(fallback)
	fallbackResult.Outcome = Succeeded
	accepted, d := ReduceResult(fallback, f, fallbackResult)
	if !d.Accepted || len(accepted.Receipts) != 2 {
		t.Fatal("fallback success missing")
	}
	fallbackResult.Outcome = QuotaExhausted
	if _, d := ReduceResult(fallback, f, fallbackResult); d.Intent != nil || d.Accepted {
		t.Fatal("recursive fallback")
	}
}
func derefLast(s State) *Receipt { return &s.Receipts[len(s.Receipts)-1] }

func TestSuppressedRequestStaysConsumedAfterFailure(t *testing.T) {
	f := readyFacts()
	a := requestFor(f)
	s, _ := ReduceRequest(State{}, f, a)
	b := a
	b.ID = "racing-request"
	b.Event = ControlledRerequest
	suppressed, d := ReduceRequest(s, f, b)
	if !d.Replay || d.Intent != nil || len(suppressed.Suppressed) != 1 || len(s.Suppressed) != 0 {
		t.Fatal("suppression not retained independently")
	}
	failure := s.Receipts[0]
	failure.Outcome = Failed
	failed, _ := ReduceResult(suppressed, f, failure)
	next, d := ReduceRequest(failed, f, b)
	if !d.Replay || d.Intent != nil || !reflect.DeepEqual(next, failed) {
		t.Fatal("suppressed event replayed after failure")
	}
	conflicting := b
	conflicting.Binding.Head = "head-b"
	f.Binding = conflicting.Binding
	if _, d := ReduceRequest(failed, f, conflicting); d.Intent != nil || d.Replay || d.Reason == "" {
		t.Fatal("suppressed ID reused for another head")
	}
}

func TestChangedBindingRequiresItsOwnResult(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*Binding)
		route  Route
	}{
		{"head", func(b *Binding) { b.Head = "head-b" }, ReviewA},
		{"author", func(b *Binding) { b.Vendor = VendorA; b.Revision++ }, ReviewB},
		{"revision", func(b *Binding) { b.Revision++ }, ReviewA},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFacts()
			s, _ := ReduceRequest(State{}, f, requestFor(f))
			oldResult := s.Receipts[0]
			oldResult.Outcome = Succeeded
			tt.change(&f.Binding)
			r := requestFor(f)
			r.ID = "new-binding"
			next, d := ReduceRequest(s, f, r)
			if d.Intent == nil || d.Intent.Route != tt.route || len(next.Receipts) != 2 {
				t.Fatalf("new binding suppressed: %+v %+v", next, d)
			}
			for _, rebind := range []bool{false, true} {
				result := oldResult
				if rebind {
					result.Request.Binding = f.Binding
					result.Route = tt.route
				}
				unchanged, d := ReduceResult(next, f, result)
				if d.Accepted || d.Intent != nil || d.Replay || d.Reason == "" || !reflect.DeepEqual(unchanged, next) {
					t.Fatalf("old result accepted (rebind=%t): %+v %+v", rebind, unchanged, d)
				}
			}
			result := next.Receipts[1]
			result.Outcome = Succeeded
			done, d := ReduceResult(next, f, result)
			if !d.Accepted || done.Receipts[0].Outcome != Pending || done.Receipts[1] != result {
				t.Fatalf("current binding result refused: %+v %+v", done, d)
			}
		})
	}
}
