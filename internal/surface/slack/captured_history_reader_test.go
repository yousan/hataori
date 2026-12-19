package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The pages served here are the real captured chains, read in place. Every
// other answer is a synthetic, labelled in-memory variant of a captured one;
// the fake chain's recorded calls are test-local scaffolding, never a
// recording.

// capturedHistoryChain answers call i with answers[i], or with answer when it
// is set, and records every request it is sent.
type capturedHistoryChain struct {
	t       *testing.T
	files   []string
	answers []historyExchangeResponse
	answer  func(ctx context.Context, i int) (historyExchangeResponse, bool)
	methods []string
	forms   []url.Values
}

func newCapturedHistoryChain(t *testing.T, files []string) *capturedHistoryChain {
	t.Helper()
	chain := &capturedHistoryChain{t: t, files: files}
	for _, file := range files {
		chain.answers = append(chain.answers, capturedHistoryResponse(loadHistoryRequestCapture(t, file)))
	}
	return chain
}

func (c *capturedHistoryChain) exchange(ctx context.Context, method string, body []byte) historyExchangeResponse {
	i := len(c.forms)
	c.methods = append(c.methods, method)
	c.forms = append(c.forms, historyRequestForm(c.t, historyWireRequest{Method: method, Body: body}))
	if c.answer != nil {
		if resp, ok := c.answer(ctx, i); ok {
			return resp
		}
	}
	if i >= len(c.answers) {
		c.t.Errorf("exchange %d past the captured chain", i)
		return historyExchangeResponse{err: errors.New("past the captured chain")}
	}
	return c.answers[i]
}

// mutate replaces answer i with a labelled in-memory variant of its capture.
func (c *capturedHistoryChain) mutate(i int, change func(map[string]json.RawMessage)) {
	c.answers[i] = historyExchangeResponse{status: 200, body: historyWireMutation(c.t, c.files[i], change)}
}

// sentLimits are the limits the requests asked for, in order.
func (c *capturedHistoryChain) sentLimits() []string {
	var limits []string
	for _, form := range c.forms {
		limits = append(limits, form.Get("limit"))
	}
	return limits
}

// capturedChainStart is the conversation and oldest a captured chain read.
func capturedChainStart(t *testing.T, files []string) (surface.Conversation, string) {
	t.Helper()
	first := loadHistoryRequestCapture(t, files[0])
	conv := surface.Conversation{Channel: first.field(t, "channel"), Thread: first.field(t, "ts")}
	after := first.field(t, "oldest")
	if conv.Channel == "" || after == "" {
		t.Fatalf("%s: recorded request lacks its conversation or oldest", files[0])
	}
	return conv, after
}

func historyStamps(messages []surface.Inbound) []string {
	var stamps []string
	for _, msg := range messages {
		stamps = append(stamps, msg.Cursor)
	}
	return stamps
}

// omitHistoryStamps is a test-local projector that omits the messages with
// the given recorded timestamps and projects the rest like
// historyIdentityProjection. calls counts every message it is given.
func omitHistoryStamps(calls *int, stamps ...string) historyMessageProjector {
	return func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
		*calls++
		msg, include, err := historyIdentityProjection(conv, message)
		if err != nil {
			return msg, include, err
		}
		return msg, include && !slices.Contains(stamps, msg.Cursor), nil
	}
}

func omitAllHistory(calls *int) historyMessageProjector {
	return func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
		*calls++
		return surface.Inbound{}, false, nil
	}
}

func requireNoHistoryResult(t *testing.T, name string, got historyReadResult, err error) {
	t.Helper()
	if err == nil || got.Complete || got.Messages != nil {
		t.Errorf("%s: = %d messages, complete %v, %v; want a failure with no result", name, len(got.Messages), got.Complete, err)
	}
}

func TestReadCapturedHistoryReplaysCapturedChains(t *testing.T) {
	// Exact recorded timestamp strings, oldest first, each once: the second
	// replies page repeats the thread root.
	want := map[string][]string{
		"bot replies":     {"1000000002.464549", "1000000006.615329", "1000000008.012749"},
		"bot history":     {"1000000002.464549", "1000000003.840689", "1000000005.238849"},
		"formats replies": {"1000000002.485449", "1000000009.370349", "1000000010.764869", "1000000013.552179"},
		"formats history": {"1000000002.485449", "1000000003.863669", "1000000005.248549", "1000000006.627819", "1000000008.000409"},
	}
	for name, files := range historyWireChains {
		t.Run(name, func(t *testing.T) {
			conv, after := capturedChainStart(t, files)
			chain := newCapturedHistoryChain(t, files)
			got, err := readCapturedHistory(context.Background(), conv, after, 8, 20, historyRequestCapturedPageLimit, chain.exchange, historyIdentityProjection)
			if err != nil || !got.Complete {
				t.Fatalf("history = %+v, %v", got, err)
			}
			if len(chain.forms) != len(files) {
				t.Fatalf("%d exchanges, want one per captured page (%d)", len(chain.forms), len(files))
			}
			// Each request is the recorded one, continuation included, byte for
			// byte.
			for i, file := range files {
				c := loadHistoryRequestCapture(t, file)
				if chain.methods[i] != c.Request.Method {
					t.Errorf("%s: method %q, recorded %q", file, chain.methods[i], c.Request.Method)
				}
				if !reflect.DeepEqual(chain.forms[i], c.form(t)) {
					t.Errorf("%s: body\n%v\nrecorded\n%v", file, chain.forms[i], c.form(t))
				}
			}
			for _, msg := range got.Messages {
				if msg.Ref.Conv != conv || msg.Ref.ID != msg.Cursor {
					t.Fatalf("message %+v", msg)
				}
			}
			if stamps := historyStamps(got.Messages); !slices.Equal(stamps, want[name]) {
				t.Fatalf("timestamps %q, want %q", stamps, want[name])
			}
		})
	}
}

// Synthetic: the captured bodies answer a read after a later cursor, as if
// the service returned records at and before it. Those records are dropped,
// yet each one spends the raw budget.
func TestReadCapturedHistoryKeepsOnlyMessagesAfterTheCursor(t *testing.T) {
	files := historyWireChains["bot history"]
	conv, _ := capturedChainStart(t, files)
	const after = "1000000002.464549"

	chain := newCapturedHistoryChain(t, files)
	got, err := readCapturedHistory(context.Background(), conv, after, 8, 3, 2, chain.exchange, historyIdentityProjection)
	want := []string{"1000000003.840689", "1000000005.238849"}
	if err != nil || !got.Complete || !slices.Equal(historyStamps(got.Messages), want) {
		t.Fatalf("history %q, complete %v, %v; want %q", historyStamps(got.Messages), got.Complete, err, want)
	}
	for i, form := range chain.forms {
		if form.Get("oldest") != after {
			t.Errorf("request %d: oldest %q, want %q", i, form.Get("oldest"), after)
		}
	}
	if limits := chain.sentLimits(); !slices.Equal(limits, []string{"2", "1"}) {
		t.Errorf("sent limits %q, want [2 1]", limits)
	}

	// The record at the cursor spent the budget the final page needed.
	chain = newCapturedHistoryChain(t, files)
	got, err = readCapturedHistory(context.Background(), conv, after, 8, 2, 2, chain.exchange, historyIdentityProjection)
	requireNoHistoryResult(t, "pre-cursor record over the budget", got, err)
	if len(chain.forms) != 1 {
		t.Errorf("%d exchanges, want the final page never requested", len(chain.forms))
	}
}

// Regression for the raw budget: messages the projector omits, duplicates
// and the replies root besides its limit spend it as fully as included ones.
// Counting only included messages, as readHistory alone does, would let each
// of these reads complete.
func TestReadCapturedHistoryRawBudgetCountsEveryRecord(t *testing.T) {
	type outcome struct {
		stamps   []string // the complete history, or nil for a failure
		err      error
		limits   []string // the limits sent
		projects int      // messages given to the projector
	}
	for name, tc := range map[string]struct {
		chain  string
		maxRaw int
		omit   []string // recorded timestamps the projector omits; nil omits nothing
		all    bool     // the projector omits every message
		want   outcome
	}{
		"filtered pages within the budget": {
			chain: "formats history", maxRaw: 5, all: true,
			want: outcome{stamps: []string{}, limits: []string{"2", "2", "1"}, projects: 5},
		},
		"filtered pages spend the budget": {
			chain: "formats history", maxRaw: 4, all: true,
			want: outcome{err: errCapturedHistoryRawBudget, limits: []string{"2", "2"}, projects: 4},
		},
		// Synthetic in effect: the service is asked for 1 and the captured page
		// holds 2, which is refused before projection.
		"page over the lowered limit": {
			chain: "formats history", maxRaw: 3, all: true,
			want: outcome{err: errHistoryExchangeBound, limits: []string{"2", "1"}, projects: 2},
		},
		"omitted root within the budget": {
			chain: "bot replies", maxRaw: 4, omit: []string{"1000000002.464549"},
			want: outcome{stamps: []string{"1000000006.615329", "1000000008.012749"}, limits: []string{"2", "1"}, projects: 4},
		},
		"omitted root spends the budget": {
			chain: "bot replies", maxRaw: 3, omit: []string{"1000000002.464549"},
			want: outcome{err: errCapturedHistoryRawBudget, limits: []string{"2"}, projects: 3},
		},
		"duplicate root spends the budget": {
			chain: "formats replies", maxRaw: 4, omit: []string{"1000000002.485449"},
			want: outcome{err: errHistoryExchangeBound, limits: []string{"2", "1"}, projects: 3},
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := historyWireChains[tc.chain]
			conv, after := capturedChainStart(t, files)
			chain := newCapturedHistoryChain(t, files)
			projects := 0
			project := omitHistoryStamps(&projects, tc.omit...)
			if tc.all {
				project = omitAllHistory(&projects)
			}
			got, err := readCapturedHistory(context.Background(), conv, after, 8, tc.maxRaw, 2, chain.exchange, project)
			if tc.want.err != nil {
				requireNoHistoryResult(t, name, got, err)
				if !errors.Is(err, tc.want.err) {
					t.Errorf("= %v, want %v", err, tc.want.err)
				}
			} else if err != nil || !got.Complete || !slices.Equal(historyStamps(got.Messages), tc.want.stamps) {
				t.Errorf("history %q, complete %v, %v; want %q", historyStamps(got.Messages), got.Complete, err, tc.want.stamps)
			}
			if limits := chain.sentLimits(); !slices.Equal(limits, tc.want.limits) {
				t.Errorf("sent limits %q, want %q", limits, tc.want.limits)
			}
			if projects != tc.want.projects {
				t.Errorf("projector got %d messages, want %d", projects, tc.want.projects)
			}
		})
	}
}

func TestReadCapturedHistoryContinuesThroughFilteredPages(t *testing.T) {
	files := historyWireChains["formats history"]
	conv, after := capturedChainStart(t, files)

	// The first page is filtered away entirely; its continuation is still
	// followed exactly.
	chain := newCapturedHistoryChain(t, files)
	projects := 0
	project := omitHistoryStamps(&projects, "1000000003.863669", "1000000002.485449")
	got, err := readCapturedHistory(context.Background(), conv, after, 8, 16, 2, chain.exchange, project)
	want := []string{"1000000005.248549", "1000000006.627819", "1000000008.000409"}
	if err != nil || !got.Complete || !slices.Equal(historyStamps(got.Messages), want) {
		t.Fatalf("history %q, complete %v, %v; want %q", historyStamps(got.Messages), got.Complete, err, want)
	}
	if len(chain.forms) != len(files) {
		t.Fatalf("%d exchanges, want %d", len(chain.forms), len(files))
	}
	for i, file := range files {
		if got, recorded := chain.forms[i].Get("cursor"), loadHistoryRequestCapture(t, file).form(t).Get("cursor"); got != recorded {
			t.Errorf("%s: cursor %q, recorded %q", file, got, recorded)
		}
	}

	// In-memory: an opaque continuation of a filtered page is sent back byte
	// for byte.
	const opaque = " bmV4dF90czox+/=é\\\"\t "
	chain = newCapturedHistoryChain(t, files)
	chain.mutate(0, func(f map[string]json.RawMessage) {
		f["response_metadata"], _ = json.Marshal(map[string]string{"next_cursor": opaque})
	})
	got, err = readCapturedHistory(context.Background(), conv, after, 8, 16, 2, chain.exchange, omitAllHistory(&projects))
	if err != nil || !got.Complete || len(got.Messages) != 0 || len(chain.forms) != len(files) {
		t.Fatalf("history %+v, %v after %d exchanges", got, err, len(chain.forms))
	}
	if sent := chain.forms[1].Get("cursor"); sent != opaque {
		t.Errorf("cursor %q, want the opaque continuation %q", sent, opaque)
	}
}

// Each failure comes on a chain's last page, after earlier pages were
// accepted, and must leave nothing that passes for history.
func TestReadCapturedHistoryFailuresLeaveNoResult(t *testing.T) {
	missingThread := loadHistoryRequestCapture(t, "bot-2026-11-28/00034-missing-thread.json")
	noChannel := loadHistoryRequestCapture(t, "bot-2026-11-28/00035-no-bot-history.json")
	for name, tc := range map[string]struct {
		chain    string
		setup    func(*capturedHistoryChain, context.CancelFunc)
		project  historyMessageProjector
		maxPages int
		calls    int
		is       []error
	}{
		// In-memory: the second page hands back the first page's continuation,
		// with every message filtered away.
		"repeated continuation": {
			chain: "formats history",
			setup: func(c *capturedHistoryChain, _ context.CancelFunc) {
				c.mutate(1, func(f map[string]json.RawMessage) {
					f["response_metadata"] = json.RawMessage(`{"next_cursor":"opaque-21"}`)
				})
			},
			project: func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
				return surface.Inbound{}, false, nil
			},
			calls: 2,
		},
		"message projected outside the conversation": {
			chain: "bot history",
			project: func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
				msg, include, err := historyIdentityProjection(conv, message)
				if msg.Cursor == "1000000005.238849" {
					msg.Ref.Conv.Channel = "foreign"
				}
				return msg, include, err
			},
			calls: 2,
		},
		// Captured gone answers in place of a chain's final page.
		"captured thread_not_found": {
			chain: "bot replies",
			setup: func(c *capturedHistoryChain, _ context.CancelFunc) {
				c.answers[1] = capturedHistoryResponse(missingThread)
			},
			calls: 2, is: []error{surface.ErrGone, errHistoryWireThreadGone},
		},
		"captured channel_not_found": {
			chain: "bot history",
			setup: func(c *capturedHistoryChain, _ context.CancelFunc) {
				c.answers[1] = capturedHistoryResponse(noChannel)
			},
			calls: 2, is: []error{surface.ErrGone, errHistoryWireChannelGone},
		},
		"transport failure": {
			chain: "formats history",
			setup: func(c *capturedHistoryChain, _ context.CancelFunc) {
				c.answers[2] = historyExchangeResponse{err: errors.New("read: connection reset")}
			},
			calls: 3, is: []error{errHistoryWireTransport},
		},
		"canceled during the final exchange": {
			chain: "formats replies",
			setup: func(c *capturedHistoryChain, cancel context.CancelFunc) {
				c.answer = func(_ context.Context, i int) (historyExchangeResponse, bool) {
					if i == 1 {
						cancel()
					}
					return historyExchangeResponse{}, false
				}
			},
			calls: 2, is: []error{context.Canceled},
		},
		"page bound before the final page": {
			chain: "formats history", maxPages: 2, calls: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := historyWireChains[tc.chain]
			conv, after := capturedChainStart(t, files)
			chain := newCapturedHistoryChain(t, files)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.setup != nil {
				tc.setup(chain, cancel)
			}
			project := tc.project
			if project == nil {
				project = historyIdentityProjection
			}
			maxPages := tc.maxPages
			if maxPages == 0 {
				maxPages = 8
			}
			got, err := readCapturedHistory(ctx, conv, after, maxPages, 16, 2, chain.exchange, project)
			requireNoHistoryResult(t, name, got, err)
			for _, kind := range tc.is {
				if !errors.Is(err, kind) {
					t.Errorf("= %v, want it to match %v", err, kind)
				}
			}
			if len(tc.is) == 0 && errors.Is(err, surface.ErrGone) {
				t.Errorf("= %v, classified as gone", err)
			}
			if len(chain.forms) != tc.calls {
				t.Errorf("%d exchanges, want %d", len(chain.forms), tc.calls)
			}
		})
	}
}

// Synthetic invalid inputs that must not reach the exchange.
func TestReadCapturedHistoryInvalidCallsNoExchange(t *testing.T) {
	files := historyWireChains["bot replies"]
	conv, after := capturedChainStart(t, files)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx                        context.Context
		conv                       surface.Conversation
		after                      string
		maxPages, maxRaw, pageSize int
		nilExchange, nilProject    bool
	}{
		"no exchange":      {nilExchange: true},
		"no projector":     {nilProject: true},
		"zero page limit":  {pageSize: -1},
		"zero page bound":  {maxPages: -1},
		"zero raw budget":  {maxRaw: -1},
		"no channel":       {conv: surface.Conversation{Thread: conv.Thread}},
		"malformed cursor": {after: "latest"},
		"context canceled": {ctx: canceled},
	} {
		chain := newCapturedHistoryChain(t, files)
		exchange, project := chain.exchange, historyMessageProjector(historyIdentityProjection)
		if tc.nilExchange {
			exchange = nil
		}
		if tc.nilProject {
			project = nil
		}
		pick := func(v, def int) int {
			if v < 0 {
				return 0
			}
			if v == 0 {
				return def
			}
			return v
		}
		ctx, c, a := tc.ctx, tc.conv, tc.after
		if ctx == nil {
			ctx = context.Background()
		}
		if c == (surface.Conversation{}) {
			c = conv
		}
		if a == "" {
			a = after
		}
		got, err := readCapturedHistory(ctx, c, a, pick(tc.maxPages, 8), pick(tc.maxRaw, 16), pick(tc.pageSize, 2), exchange, project)
		requireNoHistoryResult(t, name, got, err)
		if len(chain.forms) != 0 {
			t.Errorf("%s: %d exchanges, want none", name, len(chain.forms))
		}
	}
}
