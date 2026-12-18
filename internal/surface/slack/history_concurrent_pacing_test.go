package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// Two readers, one over a captured channel-history chain and one over a
// captured replies chain of the same channel, share one workspace pacer. The
// pages served are the real captures, answered in place; the barriers, the
// admission log and the controls are test-local scaffolding, never a
// recording. Diagnostics name traversals, pages and checks only: never a
// response body, a message text or a continuation value.

const (
	concurrentHistoryChain = "formats history" // conversations.history, three pages
	concurrentRepliesChain = "formats replies" // conversations.replies, two pages
)

// opaqueHistoryProjection projects a raw record by its timestamp alone, so
// results compare record for record without decoding an author or carrying
// any text. It omits the records with the given recorded timestamps.
func opaqueHistoryProjection(omit ...string) historyMessageProjector {
	return func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
		var record struct {
			TS string `json:"ts"`
		}
		if err := json.Unmarshal(message, &record); err != nil || record.TS == "" {
			return surface.Inbound{}, false, errors.New("opaque projector: record without a ts")
		}
		msg := surface.Inbound{Ref: surface.MessageRef{Conv: conv, ID: record.TS}, Cursor: record.TS}
		return msg, !slices.Contains(omit, record.TS), nil
	}
}

// pageTurn is one page of one traversal.
type pageTurn struct {
	chain string
	page  int
}

// concurrentViolation names a failed check without any served content.
type concurrentViolation struct {
	chain string
	page  int // -1 when the check is about the whole traversal
	check string
}

func (v concurrentViolation) String() string {
	if v.page < 0 {
		return v.chain + ": " + v.check
	}
	return fmt.Sprintf("%s page %d: %s", v.chain, v.page, v.check)
}

// The named checks.
const (
	checkTarget       = "target"       // channel or thread differs from the recorded request
	checkMethod       = "method"       // method differs from the recorded request
	checkContinuation = "continuation" // opaque cursor differs from the recorded request
	checkLimit        = "limit"        // requested limit differs from the recorded request
	checkRequest      = "request"      // another request field differs
	checkAdmission    = "admission"    // the page was not sent right after its own granted admission
	checkLateRequest  = "late request" // a request outside the schedule
	checkMissingPage  = "missing page" // a scheduled page was never requested
	checkExchanges    = "exchanges"    // the number of requests sent
	checkResult       = "result"       // the result is not the expected one
)

// sharedAdmissionLog records every admission each traversal asks the shared
// pacer for, and whether it was granted.
type sharedAdmissionLog struct {
	mu      sync.Mutex
	granted map[string][]pacedAdmissionRecord
	refused map[string]int
}

// tracedAdmission is one traversal's view of the shared pacer. Before its
// cancelAt-th wait (counted from zero) it cancels its traversal, so the
// cancellation lands between pages.
type tracedAdmission struct {
	chain    string
	shared   pacedAdmission
	log      *sharedAdmissionLog
	cancelAt int // -1: never
	cancel   context.CancelFunc
	waits    int
}

func (a *tracedAdmission) wait(ctx context.Context, channel, method string) error {
	if a.waits == a.cancelAt {
		a.cancel()
	}
	a.waits++
	err := a.shared.wait(ctx, channel, method)
	a.log.mu.Lock()
	defer a.log.mu.Unlock()
	if err != nil {
		a.log.refused[a.chain]++
	} else {
		a.log.granted[a.chain] = append(a.log.granted[a.chain], pacedAdmissionRecord{channel: channel, method: method})
	}
	return err
}

func (a *tracedAdmission) retryAfter(method string, delay time.Duration) {
	a.shared.retryAfter(method, delay)
}

// concurrentTraversalCase is one traversal's configuration and expectation.
type concurrentTraversalCase struct {
	maxRaw   int      // 0: the default budget of 20
	cancelAt int      // cancel before this page's admission; 0: never
	omit     []string // recorded timestamps its projector omits
	pages    int      // the pages it must request
	fails    bool     // false: it completes like its sequential baseline
	err      error    // when set, the failure must match it
}

type concurrentScenario struct {
	schedule   []pageTurn // the order in which pages may be exchanged
	traversals map[string]concurrentTraversalCase
}

// concurrentWiring is how the readers reach the transport. Zero is the code
// under test; the controls replace one piece with a known defect.
type concurrentWiring struct {
	// pace stands in for pacedHistoryExchange.
	pace func(pacedAdmission, historyExchange) historyExchange
	// shared, when set, returns one transport wrapper used by both traversals.
	shared func() func(historyExchange) historyExchange
	// sharedContext gives both traversals one context.
	sharedContext bool
}

type concurrentTraversalRun struct {
	chain  *capturedHistoryChain
	result historyReadResult
	err    error
}

// runConcurrentTraversals reads both chains at once through one real pacer in
// a synctest bubble, lets each page through only on its turn in the
// schedule, and returns every violated check. A goroutine left behind fails
// the bubble.
func runConcurrentTraversals(t *testing.T, sc concurrentScenario, wiring concurrentWiring) []concurrentViolation {
	t.Helper()
	pace := wiring.pace
	if pace == nil {
		pace = pacedHistoryExchange
	}
	var violations []concurrentViolation
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex // guards violations and gates
		violate := func(chain string, page int, check string) {
			mu.Lock()
			defer mu.Unlock()
			violations = append(violations, concurrentViolation{chain, page, check})
		}
		gates := make(map[pageTurn]chan struct{})
		gate := func(turn pageTurn) chan struct{} {
			mu.Lock()
			defer mu.Unlock()
			if gates[turn] == nil {
				gates[turn] = make(chan struct{})
			}
			return gates[turn]
		}
		served := make(chan pageTurn)
		finished := make(chan struct{})

		log := &sharedAdmissionLog{granted: make(map[string][]pacedAdmissionRecord), refused: make(map[string]int)}
		pacer := newPacer(time.Second)
		var shared func(historyExchange) historyExchange
		if wiring.shared != nil {
			shared = wiring.shared()
		}
		sharedCtx, sharedCancel := context.WithCancel(context.Background())
		defer sharedCancel()

		names := []string{concurrentHistoryChain, concurrentRepliesChain}
		runs := make(map[string]*concurrentTraversalRun)
		done := make(map[string]chan struct{})
		for _, name := range names {
			tc := sc.traversals[name]
			files := historyWireChains[name]
			conv, after := capturedChainStart(t, files)
			ctx, cancel := context.WithCancel(context.Background())
			if wiring.sharedContext {
				ctx, cancel = sharedCtx, sharedCancel
			}
			admission := &tracedAdmission{chain: name, shared: pacer, log: log, cancelAt: -1, cancel: cancel}
			if tc.cancelAt > 0 {
				admission.cancelAt = tc.cancelAt
			}
			run := &concurrentTraversalRun{chain: newCapturedHistoryChain(t, files)}
			runs[name] = run

			var transport historyExchange = run.chain.exchange
			if shared != nil {
				transport = shared(transport)
			}
			// The barrier: a page goes out only on its turn, right after its
			// own admission, and its turn ends once its answer is back.
			gated := func(ctx context.Context, method string, body []byte) historyExchangeResponse {
				turn := pageTurn{name, len(run.chain.forms)}
				select {
				case <-gate(turn):
				case <-finished:
					violate(name, turn.page, checkLateRequest)
					return historyExchangeResponse{err: errors.New("request outside the schedule")}
				case <-ctx.Done():
					return historyExchangeResponse{err: ctx.Err()}
				}
				log.mu.Lock()
				granted := log.granted[name]
				admitted := len(granted) == turn.page+1 && granted[turn.page] == pacedAdmissionRecord{method: method}
				log.mu.Unlock()
				if !admitted {
					violate(name, turn.page, checkAdmission)
				}
				resp := transport(ctx, method, body)
				served <- turn
				return resp
			}

			maxRaw := tc.maxRaw
			if maxRaw == 0 {
				maxRaw = 20
			}
			finish := make(chan struct{})
			done[name] = finish
			go func() {
				defer close(finish)
				defer cancel()
				run.result, run.err = readCapturedHistory(ctx, conv, after, 8, maxRaw, historyRequestCapturedPageLimit, pace(admission, gated), opaqueHistoryProjection(tc.omit...))
			}()
		}

		for _, turn := range sc.schedule {
			close(gate(turn))
			select {
			case got := <-served:
				if got != turn {
					violate(got.chain, got.page, checkLateRequest)
				}
			case <-done[turn.chain]:
				violate(turn.chain, turn.page, checkMissingPage)
			}
			// Let every traversal run until it blocks on its next turn or
			// returns, so a cancellation or a spent budget lands before the
			// other traversal's next page.
			synctest.Wait()
		}
		close(finished)
		for _, name := range names {
			<-done[name]
		}

		for _, name := range names {
			tc, run := sc.traversals[name], runs[name]
			files := historyWireChains[name]
			if len(run.chain.forms) != tc.pages {
				violate(name, -1, checkExchanges)
			}
			for i := range min(len(run.chain.forms), len(files)) {
				recorded := loadHistoryRequestCapture(t, files[i])
				if run.chain.methods[i] != recorded.Request.Method {
					violate(name, i, checkMethod)
				}
				for _, check := range requestFieldChecks(run.chain.forms[i], recorded.form(t)) {
					violate(name, i, check)
				}
			}
			log.mu.Lock()
			granted, refused := log.granted[name], log.refused[name]
			log.mu.Unlock()
			// Every request was admitted, and a cancelled traversal asks for at
			// most the one admission that its cancellation refuses.
			wantRefused := 0
			if tc.cancelAt > 0 {
				wantRefused = 1
			}
			if len(granted) != len(run.chain.forms) || (!wiring.sharedContext && refused != wantRefused) {
				violate(name, -1, checkAdmission)
			}
			method := loadHistoryRequestCapture(t, files[0]).Request.Method
			for _, record := range granted {
				if record != (pacedAdmissionRecord{method: method}) {
					violate(name, -1, checkAdmission)
				}
			}
			if !concurrentResultMatches(t, name, tc, run) {
				violate(name, -1, checkResult)
			}
		}
	})
	return violations
}

// requestFieldChecks names the checks a sent request fails against its
// recorded one, comparing every field without reporting any value.
func requestFieldChecks(sent, recorded url.Values) []string {
	var checks []string
	keys := make(map[string]bool)
	for key := range sent {
		keys[key] = true
	}
	for key := range recorded {
		keys[key] = true
	}
	for key := range keys {
		if slices.Equal(sent[key], recorded[key]) {
			continue
		}
		check := checkRequest
		switch key {
		case "channel", "ts":
			check = checkTarget
		case "cursor":
			check = checkContinuation
		case "limit":
			check = checkLimit
		}
		if !slices.Contains(checks, check) {
			checks = append(checks, check)
		}
	}
	slices.Sort(checks)
	return checks
}

// concurrentResultMatches compares a traversal's result with its sequential
// baseline: the same captured chain read alone, unpaced, with the same
// budget. A failed traversal must leave nothing that passes for history.
func concurrentResultMatches(t *testing.T, name string, tc concurrentTraversalCase, run *concurrentTraversalRun) bool {
	if tc.fails {
		return run.err != nil && (tc.err == nil || errors.Is(run.err, tc.err)) && !run.result.Complete && run.result.Messages == nil
	}
	files := historyWireChains[name]
	conv, after := capturedChainStart(t, files)
	maxRaw := tc.maxRaw
	if maxRaw == 0 {
		maxRaw = 20
	}
	want, err := readCapturedHistory(context.Background(), conv, after, 8, maxRaw, historyRequestCapturedPageLimit, newCapturedHistoryChain(t, files).exchange, opaqueHistoryProjection(tc.omit...))
	if err != nil || !want.Complete {
		t.Errorf("%s: sequential baseline failed", name)
		return false
	}
	return run.err == nil && reflect.DeepEqual(run.result, want)
}

func concurrentScenarios() map[string]concurrentScenario {
	h := func(page int) pageTurn { return pageTurn{concurrentHistoryChain, page} }
	r := func(page int) pageTurn { return pageTurn{concurrentRepliesChain, page} }
	complete := map[string]concurrentTraversalCase{
		concurrentHistoryChain: {pages: 3},
		concurrentRepliesChain: {pages: 2},
	}
	return map[string]concurrentScenario{
		"history leads": {
			schedule:   []pageTurn{h(0), r(0), h(1), r(1), h(2)},
			traversals: complete,
		},
		"replies lead": {
			schedule:   []pageTurn{r(0), h(0), r(1), h(1), h(2)},
			traversals: complete,
		},
		"history canceled between pages": {
			schedule: []pageTurn{h(0), r(0), r(1)},
			traversals: map[string]concurrentTraversalCase{
				concurrentHistoryChain: {cancelAt: 1, pages: 1, fails: true, err: context.Canceled},
				concurrentRepliesChain: {pages: 2},
			},
		},
		"replies canceled between pages": {
			schedule: []pageTurn{r(0), h(0), h(1), h(2)},
			traversals: map[string]concurrentTraversalCase{
				concurrentHistoryChain: {pages: 3},
				concurrentRepliesChain: {cancelAt: 1, pages: 1, fails: true, err: context.Canceled},
			},
		},
		// The first history page holds two records: a budget of two is spent
		// before the second page. One record is omitted, so the reader's own
		// count of included messages is not what stops it.
		"history raw budget exhausted": {
			schedule: []pageTurn{h(0), r(0), r(1)},
			traversals: map[string]concurrentTraversalCase{
				concurrentHistoryChain: {maxRaw: 2, omit: []string{"1000000003.863669"}, pages: 1, fails: true, err: errCapturedHistoryRawBudget},
				concurrentRepliesChain: {pages: 2},
			},
		},
		// The first replies page holds the root besides its limit of two: a
		// budget of three is spent before the second page. The root is
		// omitted, as above.
		"replies raw budget exhausted": {
			schedule: []pageTurn{r(0), h(0), h(1), h(2)},
			traversals: map[string]concurrentTraversalCase{
				concurrentHistoryChain: {pages: 3},
				concurrentRepliesChain: {maxRaw: 3, omit: []string{"1000000002.485449"}, pages: 1, fails: true, err: errCapturedHistoryRawBudget},
			},
		},
	}
}

// Each traversal keeps its own target, method, opaque continuation, raw
// budget and completion while its pages interleave with the other's through
// one shared pacer; a traversal that is cancelled or spends its budget
// between pages stops alone.
func TestPacedHistoryConcurrentTraversalsStayIsolated(t *testing.T) {
	for name, sc := range concurrentScenarios() {
		t.Run(name, func(t *testing.T) {
			for _, v := range runConcurrentTraversals(t, sc, concurrentWiring{}) {
				t.Errorf("%v", v)
			}
		})
	}
}

// historyRequestRewrite returns a transport wrapper that lets change edit the
// form of every request before it is sent and observe every answer.
func historyRequestRewrite(change func(form url.Values), observe func(historyExchangeResponse)) func(historyExchange) historyExchange {
	return func(next historyExchange) historyExchange {
		return func(ctx context.Context, method string, body []byte) historyExchangeResponse {
			form, err := url.ParseQuery(string(body))
			if err != nil {
				return historyExchangeResponse{err: err}
			}
			change(form)
			resp := next(ctx, method, []byte(form.Encode()))
			observe(resp)
			return resp
		}
	}
}

// historyAnswerShape is what a control reads from an answer: the count of raw
// records and the continuation, never their content.
func historyAnswerShape(resp historyExchangeResponse) (records int, next string) {
	var page struct {
		Messages []json.RawMessage `json:"messages"`
		Metadata struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if resp.err != nil || json.Unmarshal(resp.body, &page) != nil {
		return 0, ""
	}
	return len(page.Messages), page.Metadata.Next
}

// Negative controls: each wiring shares one piece of state between the
// traversals, or skips a page's admission, and must fail the named check. A
// control that passes shows the checks above cannot see that defect.
func TestPacedHistoryConcurrentControlsFailNamedChecks(t *testing.T) {
	scenarios := concurrentScenarios()
	for name, tc := range map[string]struct {
		scenario string
		wiring   concurrentWiring
		want     concurrentViolation
	}{
		// The transport keeps one continuation for both traversals and sends
		// the latest one seen with every follow-up page.
		"shared continuation": {
			scenario: "history leads",
			wiring: concurrentWiring{shared: func() func(historyExchange) historyExchange {
				var mu sync.Mutex
				latest := ""
				return historyRequestRewrite(func(form url.Values) {
					mu.Lock()
					defer mu.Unlock()
					if form.Has("cursor") && latest != "" {
						form.Set("cursor", latest)
					}
				}, func(resp historyExchangeResponse) {
					mu.Lock()
					defer mu.Unlock()
					if _, next := historyAnswerShape(resp); next != "" {
						latest = next
					}
				})
			}},
			want: concurrentViolation{concurrentHistoryChain, 1, checkContinuation},
		},
		// One raw budget of six for both traversals lowers the limits.
		"shared raw budget": {
			scenario: "history leads",
			wiring: concurrentWiring{shared: func() func(historyExchange) historyExchange {
				var mu sync.Mutex
				left := 6
				return historyRequestRewrite(func(form url.Values) {
					mu.Lock()
					defer mu.Unlock()
					if limit, err := strconv.Atoi(form.Get("limit")); err == nil && limit > left {
						form.Set("limit", strconv.Itoa(left))
					}
				}, func(resp historyExchangeResponse) {
					mu.Lock()
					defer mu.Unlock()
					records, _ := historyAnswerShape(resp)
					left -= records
				})
			}},
			want: concurrentViolation{concurrentHistoryChain, 1, checkLimit},
		},
		// Each traversal obtains admission for its first page only.
		"admission bypassed after the first page": {
			scenario: "replies lead",
			wiring: concurrentWiring{pace: func(admission pacedAdmission, exchange historyExchange) historyExchange {
				paced := pacedHistoryExchange(admission, exchange)
				admitted := false
				return func(ctx context.Context, method string, body []byte) historyExchangeResponse {
					if admitted {
						return exchange(ctx, method, body)
					}
					admitted = true
					return paced(ctx, method, body)
				}
			}},
			want: concurrentViolation{concurrentRepliesChain, 1, checkAdmission},
		},
		// Cancelling the history traversal cancels the replies one too.
		"shared cancellation": {
			scenario: "history canceled between pages",
			wiring:   concurrentWiring{sharedContext: true},
			want:     concurrentViolation{concurrentRepliesChain, -1, checkResult},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := runConcurrentTraversals(t, scenarios[tc.scenario], tc.wiring)
			if !slices.Contains(got, tc.want) {
				t.Errorf("control violated %v; want it to fail %v", got, tc.want)
			}
		})
	}
}
