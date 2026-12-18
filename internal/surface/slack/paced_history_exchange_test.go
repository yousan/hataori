package slack

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// The pages served here are the real captured chains. Every other answer is a
// labelled in-memory variant of a captured one; admission records are
// test-local scaffolding, never a recording.

// readPacedCapturedHistory reads a captured chain through the paced exchange
// with the reader's captured page limit.
func readPacedCapturedHistory(ctx context.Context, t *testing.T, chainName string, maxRaw int, admission pacedAdmission, chain *capturedHistoryChain) (historyReadResult, error) {
	t.Helper()
	conv, after := capturedChainStart(t, historyWireChains[chainName])
	return readCapturedHistory(ctx, conv, after, 8, maxRaw, historyRequestCapturedPageLimit, pacedHistoryExchange(admission, chain.exchange), historyIdentityProjection)
}

// requireAdmittedBeforeEachPage makes every exchange of chain check that the
// page it is about to send obtained exactly one fresh admission for its exact
// method, after the previous page's.
func requireAdmittedBeforeEachPage(t *testing.T, p *recordingAdmission, chain *capturedHistoryChain) {
	chain.answer = func(_ context.Context, i int) (historyExchangeResponse, bool) {
		want := pacedAdmissionRecord{method: chain.methods[i]}
		if len(p.records) != i+1 || p.records[i] != want {
			t.Fatalf("page %d exchanged with admissions %+v, want %d ending in %+v", i, p.records, i+1, want)
		}
		return historyExchangeResponse{}, false
	}
}

func TestPacedHistoryExchangeReplaysCapturedChainsAfterAdmission(t *testing.T) {
	for name, files := range historyWireChains {
		t.Run(name, func(t *testing.T) {
			// What the unpaced reader returns for the same captures.
			conv, after := capturedChainStart(t, files)
			want, err := readCapturedHistory(context.Background(), conv, after, 8, 20, historyRequestCapturedPageLimit, newCapturedHistoryChain(t, files).exchange, historyIdentityProjection)
			if err != nil || !want.Complete {
				t.Fatalf("unpaced history = %+v, %v", want, err)
			}

			p := &recordingAdmission{}
			chain := newCapturedHistoryChain(t, files)
			requireAdmittedBeforeEachPage(t, p, chain)
			got, err := readPacedCapturedHistory(context.Background(), t, name, 20, p, chain)
			if err != nil || !got.Complete || !reflect.DeepEqual(got, want) {
				t.Fatalf("paced history = %+v, %v; want %+v", got, err, want)
			}
			if len(chain.forms) != len(files) || len(p.records) != len(files) {
				t.Fatalf("%d exchanges and admissions %+v, want one of each per captured page (%d)", len(chain.forms), p.records, len(files))
			}
			// Each request is the recorded one, opaque continuation included,
			// admitted under its own method with no channel key and no
			// cooldown inferred.
			for i, file := range files {
				c := loadHistoryRequestCapture(t, file)
				if chain.methods[i] != c.Request.Method || !reflect.DeepEqual(chain.forms[i], c.form(t)) {
					t.Errorf("%s: sent %q %v, recorded %q %v", file, chain.methods[i], chain.forms[i], c.Request.Method, c.form(t))
				}
				if p.records[i] != (pacedAdmissionRecord{method: c.Request.Method}) {
					t.Errorf("%s: admission %+v, want method %q only", file, p.records[i], c.Request.Method)
				}
			}
		})
	}
}

// The captured first replies page holds the thread root besides its limit of
// two. With a raw budget of two it is over the bound, and nothing passes for
// history even though the page was admitted and read.
func TestPacedHistoryExchangeKeepsRawMessageBound(t *testing.T) {
	p := &recordingAdmission{}
	chain := newCapturedHistoryChain(t, historyWireChains["bot replies"])
	got, err := readPacedCapturedHistory(context.Background(), t, "bot replies", 2, p, chain)
	requireNoHistoryResult(t, "over the raw bound", got, err)
	if !errors.Is(err, errHistoryExchangeBound) || len(chain.forms) != 1 || len(p.records) != 1 {
		t.Fatalf("= %v after %d exchanges and admissions %+v; want the bound error after one of each", err, len(chain.forms), p.records)
	}
}

// Invalid input, including a request the reader cannot encode, obtains no
// admission and calls no transport.
func TestPacedHistoryExchangeInvalidHasNoEffects(t *testing.T) {
	files := historyWireChains["bot replies"]
	conv, after := capturedChainStart(t, files)
	for _, mode := range []string{"no channel", "bad channel", "bad thread", "malformed cursor", "no admission", "no exchange", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			p := &recordingAdmission{}
			var admission pacedAdmission = p
			chain := newCapturedHistoryChain(t, files)
			exchange := historyExchange(chain.exchange)
			c, a := conv, after
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "no channel":
				c.Channel = ""
			case "bad channel":
				c.Channel += "\xff"
			case "bad thread":
				c.Thread += "\xff"
			case "malformed cursor":
				a = "latest"
			case "no admission":
				admission = nil
			case "no exchange":
				exchange = nil
			case "canceled":
				cancel()
			}
			got, err := readCapturedHistory(ctx, c, a, 8, 20, historyRequestCapturedPageLimit, pacedHistoryExchange(admission, exchange), historyIdentityProjection)
			requireNoHistoryResult(t, mode, got, err)
			if len(p.records) != 0 || len(chain.forms) != 0 {
				t.Fatalf("admissions %+v and %d exchanges, want none", p.records, len(chain.forms))
			}
		})
	}
}

// Called directly with a method that is not a history read, the paced
// exchange obtains no admission under that key.
func TestPacedHistoryExchangeAdmitsOnlyHistoryMethods(t *testing.T) {
	for _, method := range []string{"", "chat.postMessage", "conversations.open", "conversations.History"} {
		p := &recordingAdmission{}
		fake := &fakeHistoryExchange{}
		resp := pacedHistoryExchange(p, fake.exchange)(context.Background(), method, []byte("channel=C1"))
		if resp.err == nil || resp.body != nil || len(p.records) != 0 || fake.calls != 0 {
			t.Errorf("%q: answered %+v after admissions %+v and %d exchanges", method, resp, p.records, fake.calls)
		}
	}
}

// Admission is refused or cancelled on the first or a later page. The page
// that was not admitted is never sent, and the read fails with no result.
func TestPacedHistoryExchangeRefusedAdmissionSendsNothing(t *testing.T) {
	refused := errors.New("admission refused")
	for _, tc := range []struct {
		mode  string
		page  int // the page whose admission fails
		cause error
	}{
		{"refused on the first page", 0, refused},
		{"refused on a later page", 1, refused},
		{"canceled during admission", 1, context.Canceled},
		{"canceled after admission", 0, context.Canceled},
		{"canceled after a later admission", 1, context.Canceled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := &recordingAdmission{}
			p.afterWait = func() {
				if len(p.records) != tc.page+1 {
					return
				}
				switch tc.mode {
				case "canceled after admission", "canceled after a later admission":
					cancel() // admission granted, then the caller stops waiting
				case "canceled during admission":
					cancel()
					p.waitError = context.Canceled
				default:
					p.waitError = refused
				}
			}
			chain := newCapturedHistoryChain(t, historyWireChains["formats history"])
			got, err := readPacedCapturedHistory(ctx, t, "formats history", 20, p, chain)
			requireNoHistoryResult(t, tc.mode, got, err)
			if !errors.Is(err, tc.cause) {
				t.Errorf("= %v, want it to match %v", err, tc.cause)
			}
			if len(chain.forms) != tc.page || len(p.records) != tc.page+1 {
				t.Fatalf("%d exchanges after admissions %+v; want %d exchanges and %d admissions", len(chain.forms), p.records, tc.page, tc.page+1)
			}
		})
	}
}

// Gone, malformed and rate-limited answers on a chain's final page stay
// errors. None is retried, none is read as a Retry-After, and none passes for
// a complete empty history.
func TestPacedHistoryExchangeFailuresStayErrors(t *testing.T) {
	missingThread := loadHistoryRequestCapture(t, "bot-2026-11-28/00034-missing-thread.json")
	noChannel := loadHistoryRequestCapture(t, "bot-2026-11-28/00035-no-bot-history.json")
	for name, tc := range map[string]struct {
		chain string
		setup func(*capturedHistoryChain)
		is    []error
	}{
		"captured thread_not_found": {
			chain: "bot replies",
			setup: func(c *capturedHistoryChain) { c.answers[1] = capturedHistoryResponse(missingThread) },
			is:    []error{surface.ErrGone, errHistoryWireThreadGone},
		},
		"captured channel_not_found": {
			chain: "bot history",
			setup: func(c *capturedHistoryChain) { c.answers[1] = capturedHistoryResponse(noChannel) },
			is:    []error{surface.ErrGone, errHistoryWireChannelGone},
		},
		// In-memory corruptions of the captured final page.
		"truncated body": {
			chain: "formats history",
			setup: func(c *capturedHistoryChain) { c.answers[2].body = c.answers[2].body[:len(c.answers[2].body)/2] },
			is:    []error{errHistoryWireMalformed},
		},
		"messages not an array": {
			chain: "formats replies",
			setup: func(c *capturedHistoryChain) {
				c.mutate(1, func(f map[string]json.RawMessage) { f["messages"] = json.RawMessage(`{}`) })
			},
			is: []error{errHistoryExchangePage},
		},
		"HTTP 429 with the captured body": {
			chain: "bot history",
			setup: func(c *capturedHistoryChain) { c.answers[1].status = 429 },
			is:    []error{errHistoryWireStatus},
		},
		"ratelimited API error": {
			chain: "bot replies",
			setup: func(c *capturedHistoryChain) {
				c.mutate(1, func(f map[string]json.RawMessage) {
					f["ok"] = json.RawMessage(`false`)
					f["error"] = json.RawMessage(`"ratelimited"`)
				})
			},
			is: []error{errHistoryWireAPI},
		},
		"transport error naming a rate limit": {
			chain: "formats replies",
			setup: func(c *capturedHistoryChain) {
				c.answers[1] = historyExchangeResponse{err: errors.New("429 Too Many Requests; Retry-After: 30")}
			},
			is: []error{errHistoryWireTransport},
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := historyWireChains[tc.chain]
			p := &recordingAdmission{}
			chain := newCapturedHistoryChain(t, files)
			tc.setup(chain)
			got, err := readPacedCapturedHistory(context.Background(), t, tc.chain, 20, p, chain)
			requireNoHistoryResult(t, name, got, err)
			for _, kind := range tc.is {
				if !errors.Is(err, kind) {
					t.Errorf("= %v, want it to match %v", err, kind)
				}
			}
			if !slices.Contains(tc.is, surface.ErrGone) && errors.Is(err, surface.ErrGone) {
				t.Errorf("= %v, classified as gone", err)
			}
			if len(chain.forms) != len(files) || len(p.records) != len(files) {
				t.Fatalf("%d exchanges after admissions %+v; want one admission and one exchange per page", len(chain.forms), p.records)
			}
			for _, record := range p.records {
				if record.delay != 0 || record.channel != "" {
					t.Fatalf("admissions %+v: a cooldown was inferred or a channel key used", p.records)
				}
			}
		})
	}
}

// A real pacer: a Retry-After that another caller published for the method
// holds the first page, and one published between pages holds the next, so
// every page waits for its own admission.
func TestPacedHistoryExchangeHonorsSharedMethodCooldown(t *testing.T) {
	for _, name := range []string{"bot replies", "bot history"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				files := historyWireChains[name]
				method := loadHistoryRequestCapture(t, files[0]).Request.Method
				p := newPacer(time.Second)
				start := time.Now()
				p.retryAfter(method, 2*time.Second) // trusted scheduling input, not wire evidence
				chain := newCapturedHistoryChain(t, files)
				var at []time.Duration
				chain.answer = func(_ context.Context, i int) (historyExchangeResponse, bool) {
					at = append(at, time.Since(start))
					if i == 0 {
						p.retryAfter(method, 3*time.Second)
					}
					return historyExchangeResponse{}, false
				}
				got, err := readPacedCapturedHistory(context.Background(), t, name, 20, p, chain)
				if err != nil || !got.Complete {
					t.Fatalf("history = %+v, %v", got, err)
				}
				if want := []time.Duration{2 * time.Second, 5 * time.Second}; !slices.Equal(at, want) {
					t.Fatalf("pages exchanged at %v, want %v", at, want)
				}
			})
		})
	}
}

func TestPacedHistoryExchangeCancelDuringCooldownSendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := historyWireChains["formats replies"]
		method := loadHistoryRequestCapture(t, files[0]).Request.Method
		p := newPacer(time.Second)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		chain := newCapturedHistoryChain(t, files)
		chain.answer = func(_ context.Context, i int) (historyExchangeResponse, bool) {
			if i == 0 {
				p.retryAfter(method, time.Hour)
				go func() { time.Sleep(time.Second); cancel() }()
			}
			return historyExchangeResponse{}, false
		}
		got, err := readPacedCapturedHistory(ctx, t, "formats replies", 20, p, chain)
		requireNoHistoryResult(t, "canceled during cooldown", got, err)
		if !errors.Is(err, context.Canceled) || len(chain.forms) != 1 {
			t.Fatalf("= %v after %d exchanges; want cancellation before the second page", err, len(chain.forms))
		}
	})
}
