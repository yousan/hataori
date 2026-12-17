package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

type historyAuthorObserver func(messageAddressWireInput, []byte) ([]messageObservation, error)
type historyAuthorReader func(context.Context, surface.Conversation, string, int, int, int, historyExchange, historyMessageProjector) (historyReadResult, error)

// This projector's explicit normalized fixture policy is not author admission:
// include a record only if it has its own user and keep accepts it. Bot is a
// test-supplied kind, never inferred provenance. A replies root is deliberately
// projected into the requested conversation; its observed address stays intact
// in the trace. No production classifier or driver is wired by these tests.
func historyAuthorProjector(trace *[]messageObservation, observe historyAuthorObserver, keep func(messageObservation) bool) historyMessageProjector {
	return func(conv surface.Conversation, raw json.RawMessage) (surface.Inbound, bool, error) {
		observations, err := observe(messageAddressWireInput{Workspace: historyObservationWorkspace, Channel: conv.Channel}, raw)
		if err != nil {
			return surface.Inbound{}, false, err
		}
		if len(observations) != 1 {
			return surface.Inbound{}, false, errors.New("test projector requires one observation")
		}
		o := observations[0]
		*trace = append(*trace, o)
		if !o.Author.User.Present || (keep != nil && !keep(o)) {
			return surface.Inbound{}, false, nil
		}
		return surface.Inbound{
			Ref: surface.MessageRef{Conv: conv, ID: o.Content.Address.ID}, Cursor: o.Content.Address.ID,
			Text: o.Content.Text, Author: surface.Author{Kind: surface.Bot, ID: o.Author.User.Value},
		}, true, nil
	}
}

// Read expected tuples directly from the fixtures with the existing independent
// test oracle, never the production observer. Mutations below are labelled
// in-memory variants; unchanged replay passes the original bodies to exchange.
func historyAuthorExpected(t *testing.T, chain *capturedHistoryChain, pages int) []messageObservation {
	t.Helper()
	var want []messageObservation
	for i := range pages {
		capture := loadHistoryWireCapture(t, chain.files[i])
		capture.Body = chain.answers[i].body
		want = append(want, historyObservationExpected(t, historyObservationInput(t, capture), historyRecordedMessages(t, capture))...)
	}
	return want
}

func historyAuthorTraceCheck(got, want []messageObservation) error {
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("same-object author/content/address: got %+v; want %+v", got, want)
	}
	return nil
}

// All captured stamps have the same width, so string ordering is timestamp
// ordering here. This expected result does not call the production reducer.
func historyAuthorResultCheck(got historyReadResult, conv surface.Conversation, after string, observations []messageObservation, keep func(messageObservation) bool) error {
	var want []surface.Inbound
	seen := map[string]bool{}
	for _, o := range observations {
		id := o.Content.Address.ID
		if !o.Author.User.Present || (keep != nil && !keep(o)) || id <= after || seen[id] {
			continue
		}
		seen[id] = true
		want = append(want, surface.Inbound{
			Ref: surface.MessageRef{Conv: conv, ID: id}, Cursor: id, Text: o.Content.Text,
			Author: surface.Author{Kind: surface.Bot, ID: o.Author.User.Value},
		})
	}
	slices.SortFunc(want, func(a, b surface.Inbound) int { return strings.Compare(a.Cursor, b.Cursor) })
	return historyAuthorMessagesCheck(got, want)
}

func historyAuthorMessagesCheck(got historyReadResult, want []surface.Inbound) error {
	if !got.Complete || len(got.Messages) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got.Messages, want)) {
		return fmt.Errorf("once-only oldest-first author/content/address: got %+v; want %+v", got, want)
	}
	return nil
}

func TestHistoryAuthorTraversalCapturedChains(t *testing.T) {
	for _, name := range historyObservationChainOrder() {
		t.Run(name, func(t *testing.T) {
			files := historyWireChains[name]
			chain := newCapturedHistoryChain(t, files)
			conv, after := capturedChainStart(t, files)
			var trace []messageObservation
			got, err := readCapturedHistory(context.Background(), conv, after, 8, 20, 2, chain.exchange, historyAuthorProjector(&trace, observeMessageWire, nil))
			if err != nil {
				t.Fatal(err)
			}
			want := historyAuthorExpected(t, chain, len(files))
			if err := historyAuthorTraceCheck(trace, want); err != nil {
				t.Fatal(err)
			}
			if err := historyAuthorResultCheck(got, conv, after, want, nil); err != nil {
				t.Fatal(err)
			}
			if len(chain.forms) != len(files) {
				t.Fatalf("exchanges = %d, want %d", len(chain.forms), len(files))
			}
			for i, file := range files {
				recorded := loadHistoryRequestCapture(t, file)
				if chain.methods[i] != recorded.Request.Method || !reflect.DeepEqual(chain.forms[i], recorded.form(t)) {
					t.Fatalf("page %d: request differs from same-run capture", i)
				}
			}
		})
	}
}

// Synthetic normalized reads ask the unchanged captured pages for a later
// cursor or omit records. Every raw record must still consume the shared bound.
func historyAuthorBudgetCheck(t *testing.T, read historyAuthorReader) error {
	t.Helper()
	for _, tc := range []struct {
		name, chain, after      string
		budget, pages, projects int
		limits                  []string
		omitAll, complete       bool
	}{
		{"all filtered complete", "formats history", "", 5, 3, 5, []string{"2", "2", "1"}, true, true},
		{"all filtered exhausted", "formats history", "", 4, 2, 4, []string{"2", "2"}, true, false},
		{"duplicate root complete", "bot replies", "", 4, 2, 4, []string{"2", "1"}, false, true},
		{"duplicate root exhausted", "formats replies", "", 4, 2, 3, []string{"2", "1"}, false, false},
		{"pre-cursor complete", "bot history", "1000000002.464549", 3, 2, 3, []string{"2", "1"}, false, true},
		{"pre-cursor exhausted", "bot history", "1000000002.464549", 2, 1, 2, []string{"2"}, false, false},
	} {
		chain := newCapturedHistoryChain(t, historyWireChains[tc.chain])
		conv, after := capturedChainStart(t, chain.files)
		if tc.after != "" {
			after = tc.after
		}
		keep := func(messageObservation) bool { return !tc.omitAll }
		var trace []messageObservation
		got, err := read(context.Background(), conv, after, 8, tc.budget, 2, chain.exchange, historyAuthorProjector(&trace, observeMessageWire, keep))
		if tc.complete {
			if err != nil {
				return fmt.Errorf("%s: %w", tc.name, err)
			}
			if err := historyAuthorResultCheck(got, conv, after, historyAuthorExpected(t, chain, tc.pages), keep); err != nil {
				return fmt.Errorf("%s: %w", tc.name, err)
			}
		} else if err == nil || got.Complete || got.Messages != nil {
			return fmt.Errorf("raw traversal budget (%s): got %+v, %v; want incomplete with no messages", tc.name, got, err)
		}
		if len(chain.forms) != tc.pages || len(trace) != tc.projects || !slices.Equal(chain.sentLimits(), tc.limits) {
			return fmt.Errorf("raw traversal budget (%s): exchanges %d, observations %d, limits %v; want %d, %d, %v", tc.name, len(chain.forms), len(trace), chain.sentLimits(), tc.pages, tc.projects, tc.limits)
		}
		// An oversized page is rejected before its records reach the observer.
		expected := historyAuthorExpected(t, chain, tc.pages)
		if err := historyAuthorTraceCheck(trace, expected[:tc.projects]); err != nil {
			return err
		}
	}
	return nil
}

func TestHistoryAuthorTraversalRawBudget(t *testing.T) {
	if err := historyAuthorBudgetCheck(t, readCapturedHistory); err != nil {
		t.Fatal(err)
	}
}

// These variants leave normalized-budget headroom by omitting a different
// record. Otherwise readHistory's own message charge could mask a regression
// that stopped charging raw duplicates or records before the cursor.
func TestHistoryAuthorTraversalRawBudgetBeforeReduction(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		name, chainName := "pre-cursor", "bot history"
		if duplicate {
			name, chainName = "duplicate", "bot replies"
		}
		t.Run(name, func(t *testing.T) {
			files := slices.Clone(historyWireChains[chainName])
			if duplicate {
				// Labelled in-memory chain: make page two non-final and use
				// that same capture as a final third answer if wrongly reached.
				files = append(files, files[1])
			}
			chain := newCapturedHistoryChain(t, files)
			conv, after := capturedChainStart(t, files)
			budget, pages, projects := 2, 1, 2
			omit := "1000000003.840689"
			limits := []string{"2"}
			if duplicate {
				budget, pages, projects = 4, 2, 4
				omit = "1000000006.615329"
				limits = []string{"2", "1"}
				chain.mutate(1, func(m map[string]json.RawMessage) {
					m["has_more"] = json.RawMessage(`true`)
					m["response_metadata"] = json.RawMessage(`{"next_cursor":"synthetic-after-duplicate"}`)
				})
			} else {
				// Omit the at-cursor record while projecting the strictly
				// older one. Both must spend raw budget before reduction.
				after = omit
			}
			var trace []messageObservation
			got, err := readCapturedHistory(context.Background(), conv, after, 8, budget, 2, chain.exchange, historyAuthorProjector(&trace, observeMessageWire, func(o messageObservation) bool {
				return o.Content.Address.ID != omit
			}))
			if !errors.Is(err, errCapturedHistoryRawBudget) || got.Complete || got.Messages != nil {
				t.Fatalf("raw %s charged before reduction: got %+v, %v; want raw exhaustion with no result", name, got, err)
			}
			if len(chain.forms) != pages || len(trace) != projects || !slices.Equal(chain.sentLimits(), limits) {
				t.Fatalf("raw %s charged before reduction: exchanges %d, observations %d, limits %v; want %d, %d, %v", name, len(chain.forms), len(trace), chain.sentLimits(), pages, projects, limits)
			}
			if err := historyAuthorTraceCheck(trace, historyAuthorExpected(t, chain, pages)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// In-memory variants remove all author fields, or only user, on a later page.
// For replies, attach the same-run captured parent as an embedded root; it and
// parent_user_id remain available as bait but confer no reply identity.
func historyAuthorAbsentCheck(t *testing.T, observe historyAuthorObserver) error {
	t.Helper()
	for _, name := range []string{"bot history", "formats replies"} {
		for _, userOnly := range []bool{false, true} {
			chain := newCapturedHistoryChain(t, historyWireChains[name])
			conv, after := capturedChainStart(t, chain.files)
			capture := loadHistoryWireCapture(t, chain.files[1])
			records := historyRecordedMessages(t, capture)
			last := len(records) - 1
			records[last] = messageAddressMutate(t, records[last], func(m map[string]any) {
				delete(m, "user")
				if !userOnly {
					for _, key := range []string{"bot_id", "app_id", "bot_profile"} {
						delete(m, key)
					}
				}
				if name == "formats replies" {
					if m["parent_user_id"] == nil {
						t.Fatal("control: captured reply lacks parent_user_id")
					}
					m["root"] = records[0]
				}
			})
			chain.answers[1].body = historyObservationPageBody(t, capture.Body, records)
			var trace []messageObservation
			got, err := readCapturedHistory(context.Background(), conv, after, 8, 20, 2, chain.exchange, historyAuthorProjector(&trace, observe, nil))
			if err != nil {
				return err
			}
			want := historyAuthorExpected(t, chain, len(chain.files))
			author := want[len(want)-1].Author
			if author.User.Present || (!userOnly && author != (messageAuthorFields{})) || (userOnly && !author.BotID.Present) || !want[len(want)-2].Author.User.Present {
				t.Fatal("control: absent fields, retained fields or preceding author not exercised")
			}
			if err := historyAuthorTraceCheck(trace, want); err != nil {
				return err
			}
			if err := historyAuthorResultCheck(got, conv, after, want, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestHistoryAuthorTraversalAbsentAuthor(t *testing.T) {
	if err := historyAuthorAbsentCheck(t, observeMessageWire); err != nil {
		t.Fatal(err)
	}
}

// Labelled adversarial mutations of a later page, after earlier observations
// were accepted. Even an omit-all policy must observe and refuse bad identity.
func TestHistoryAuthorTraversalLaterInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   error
	}{
		{"conflicting profile id", func(m map[string]any) { messageAddressObject(m, "bot_profile")["id"] = authorFieldsOtherHook }, errAuthorFieldsConflict},
		{"malformed user", func(m map[string]any) { m["user"] = nil }, errAuthorFieldsMalformed},
	} {
		for _, omitAll := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/omit-all=%v", tc.name, omitAll), func(t *testing.T) {
				chain := newCapturedHistoryChain(t, historyWireChains["formats replies"])
				conv, after := capturedChainStart(t, chain.files)
				capture := loadHistoryWireCapture(t, chain.files[1])
				records := historyRecordedMessages(t, capture)
				records[len(records)-1] = messageAddressMutate(t, records[len(records)-1], tc.change)
				chain.answers[1].body = historyObservationPageBody(t, capture.Body, records)
				var trace []messageObservation
				got, err := readCapturedHistory(context.Background(), conv, after, 8, 20, 2, chain.exchange, historyAuthorProjector(&trace, observeMessageWire, func(messageObservation) bool { return !omitAll }))
				if !errors.Is(err, tc.want) || got.Complete || got.Messages != nil {
					t.Fatalf("later identity refusal: %+v, %v; want %v and no result", got, err, tc.want)
				}
				// Three records on page one and the repeated root on page two
				// were observed before the corrupted final record.
				if len(chain.forms) != 2 || len(trace) != 4 {
					t.Fatalf("control: exchanges %d, earlier observations %d; want 2, 4", len(chain.forms), len(trace))
				}
			})
		}
	}
}

func TestHistoryAuthorTraversalNegativeControls(t *testing.T) {
	t.Run("previous record author carried across pages", func(t *testing.T) {
		var previous messageAuthorFields
		carry := func(in messageAddressWireInput, raw []byte) ([]messageObservation, error) {
			observations, err := observeMessageWire(in, raw)
			for i := range observations {
				if !observations[i].Author.User.Present {
					observations[i].Author = previous
				}
				previous = observations[i].Author
			}
			return observations, err
		}
		if err := historyAuthorAbsentCheck(t, carry); err == nil || !strings.Contains(err.Error(), "same-object author/content/address") {
			t.Fatalf("negative control must fail the named tuple assertion; got %v", err)
		}
	})
	t.Run("raw traversal charging bypassed", func(t *testing.T) {
		// Compileable broken composition: retain the real exchange, projector
		// and reducer, but omit readCapturedHistory's shared raw charge.
		bypass := func(ctx context.Context, conv surface.Conversation, after string, maxPages, maxRaw, pageLimit int, exchange historyExchange, project historyMessageProjector) (historyReadResult, error) {
			return readHistory(ctx, conv, after, maxPages, maxRaw, func(ctx context.Context, req historyReadRequest) (historyReadPage, error) {
				var body []byte
				_, err := exchangeHistoryPage(ctx, req, pageLimit, func(ctx context.Context, method string, wire []byte) historyExchangeResponse {
					resp := exchange(ctx, method, wire)
					body = slices.Clone(resp.body)
					return resp
				})
				if err != nil {
					return historyReadPage{}, err
				}
				return projectHistoryPage(req, body, req.Limit, project)
			})
		}
		if err := historyAuthorBudgetCheck(t, bypass); err == nil || !strings.Contains(err.Error(), "raw traversal budget") {
			t.Fatalf("negative control must fail the named budget assertion; got %v", err)
		}
	})
}
