package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are labelled negative mutations of committed captures, not additional
// service evidence. Keep duplicate members in the bytes sent to the real
// classifier and exchange; unmarshalling into a map would erase the defect.
func TestHistoryErrorAmbiguity(t *testing.T) {
	for _, file := range []string{"00034-missing-thread.json", "00035-no-bot-history.json"} {
		t.Run(file, func(t *testing.T) {
			c := loadHistoryRequestCapture(t, "bot-2026-11-28/"+file)
			kind := errHistoryWireThreadGone
			if c.Request.Method == historyWireHistory {
				kind = errHistoryWireChannelGone
			}
			t.Run("original capture", func(t *testing.T) {
				checkHistoryAmbiguityResult(t, c, c.Body, kind, surface.ErrGone)
			})
			t.Run("other method is unknown", func(t *testing.T) {
				other := c
				other.Request.Body = map[string]json.RawMessage{"channel": c.Request.Body["channel"]}
				if c.Request.Method == historyWireReplies {
					other.Request.Method = historyWireHistory
				} else {
					other.Request.Method = historyWireReplies
					// A normalized test request, not a newly recorded root.
					other.Request.Body["ts"] = json.RawMessage(`"1000000001.000001"`)
				}
				checkHistoryAmbiguityResult(t, other, c.Body, errHistoryWireAPI)
			})

			const marker = "private-provider-diagnostic-2785"
			body := addHistoryAmbiguityMember(c.Body, `"diagnostic":"`+marker+`"`, false)
			t.Run("unrelated metadata stays quiet", func(t *testing.T) {
				checkHistoryAmbiguityResult(t, c, addHistoryAmbiguityMember(body, `"response_metadata":{"warnings":["`+marker+`"]}`, false), kind, surface.ErrGone)
			})
			t.Run("unknown provider error stays quiet", func(t *testing.T) {
				checkHistoryAmbiguityResult(t, c, replaceHistoryWireField(t, body, "error", []byte(`"`+marker+`"`)), errHistoryWireAPI)
			})
			for _, tc := range []struct {
				name string
				body []byte
			}{
				{"duplicate ok before", addHistoryAmbiguityMember(body, `"ok":true`, true)},
				{"duplicate ok after", addHistoryAmbiguityMember(body, `"ok":true`, false)},
				{"duplicate identical ok", addHistoryAmbiguityMember(body, `"ok":false`, false)},
				{"duplicate error before", addHistoryAmbiguityMember(body, `"error":"`+marker+`"`, true)},
				{"duplicate error after", addHistoryAmbiguityMember(body, `"error":"`+marker+`"`, false)},
				{"duplicate identical error", addHistoryAmbiguityMember(body, `"error":`+string(historyAmbiguityErrorCode(t, c.Body)), false)},
				{"duplicate private field", addHistoryAmbiguityMember(addHistoryAmbiguityMember(body, `"`+marker+`":1`, true), `"`+marker+`":2`, false)},
				{"escaped duplicate ok", addHistoryAmbiguityMember(body, `"\u006fk":false`, false)},
				{"escaped duplicate error", addHistoryAmbiguityMember(body, `"\u0065rror":"`+marker+`"`, true)},
				{"case ambiguous ok before", addHistoryAmbiguityMember(body, `"OK":true`, true)},
				{"case ambiguous ok after", addHistoryAmbiguityMember(body, `"Ok":true`, false)},
				{"case ambiguous error before", addHistoryAmbiguityMember(body, `"ERROR":"`+marker+`"`, true)},
				{"case ambiguous error after", addHistoryAmbiguityMember(body, `"eRrOr":"`+marker+`"`, false)},
				{"unicode case ambiguous ok", addHistoryAmbiguityMember(body, `"o\u212a":true`, false)},
				{"noncanonical ok only", bytes.Replace(body, []byte(`"ok"`), []byte(`"OK"`), 1)},
				{"noncanonical error only", bytes.Replace(body, []byte(`"error"`), []byte(`"ERROR"`), 1)},
				{"invalid UTF-8 in unknown value", addHistoryAmbiguityMember(body, "\"detail\":\"\xff\"", false)},
				{"invalid UTF-8 in unknown key", addHistoryAmbiguityMember(body, "\"\xff\":null", false)},
				{"trailing JSON", append(bytes.Clone(body), []byte(` {"ok":true}`)...)},
				{"trailing garbage", append(bytes.Clone(body), []byte(marker)...)},
				{"contradictory success and error", replaceHistoryWireField(t, body, "ok", []byte(`true`))},
				{"failure with messages", addHistoryAmbiguityMember(body, `"messages":[]`, false)},
				{"failure with has_more", addHistoryAmbiguityMember(body, `"has_more":false`, false)},
				{"failure with next cursor", addHistoryAmbiguityMember(body, `"response_metadata":{"next_cursor":"`+marker+`"}`, false)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					checkHistoryAmbiguityResult(t, c, tc.body, errHistoryWireMalformed)
				})
			}
		})
	}
}

func addHistoryAmbiguityMember(body []byte, member string, before bool) []byte {
	body = bytes.TrimSpace(body)
	if before {
		return append([]byte("{"+member+","), body[1:]...)
	}
	return append(bytes.Clone(body[:len(body)-1]), []byte(","+member+"}")...)
}

func historyAmbiguityErrorCode(t *testing.T, body []byte) []byte {
	t.Helper()
	fields, err := decodeHistoryWireObject(body)
	if err != nil {
		t.Fatal(err)
	}
	return fields["error"]
}

func checkHistoryAmbiguityResult(t *testing.T, c historyRequestCapture, body []byte, want ...error) {
	t.Helper()
	classified := classifyHistoryWire(c.Request.Method, c.Status, body, nil)
	checkHistoryWireKinds(t, classified, want...)
	fake := &fakeHistoryExchange{resp: historyExchangeResponse{status: c.Status, body: body}}
	page, exchanged := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
	checkHistoryWireKinds(t, exchanged, want...)
	requireNoHistoryPage(t, "ambiguous or failed response", page)
	if fake.calls != 1 || fake.method != c.Request.Method {
		t.Errorf("exchange calls = %d, method = %q; want one %q", fake.calls, fake.method, c.Request.Method)
	}
	if classified.Error() != exchanged.Error() {
		t.Error("exchange did not preserve the classifier's bounded diagnostic")
	}
	for _, err := range []error{classified, exchanged} {
		checkHistoryWireQuiet(t, err, string(body), "private-provider-diagnostic-2785")
		// Callers may wrap the error without exposing response data, including
		// duplicate field names and arbitrary provider diagnostics.
		wrapped := fmt.Errorf("read history: %w", err)
		if got, want := fmt.Sprintf("%+v", wrapped), "read history: "+err.Error(); got != want {
			t.Error("wrapped diagnostic contains more than the fixed message")
		}
	}
}

func TestHistoryErrorAmbiguityTransportAndCancellation(t *testing.T) {
	c := loadHistoryRequestCapture(t, "bot-2026-11-28/00034-missing-thread.json")
	body := addHistoryAmbiguityMember(c.Body, `"ok":true`, true)
	const marker = "private-transport-diagnostic-2785"
	for _, cause := range []error{errors.New(marker), context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			classified := classifyHistoryWire(c.Request.Method, c.Status, body, cause)
			checkHistoryWireKinds(t, classified, errHistoryWireTransport)
			fake := &fakeHistoryExchange{resp: historyExchangeResponse{status: c.Status, body: body, err: cause}}
			page, exchanged := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
			checkHistoryWireKinds(t, exchanged, errHistoryWireTransport)
			requireNoHistoryPage(t, "transport failure", page)
			for _, err := range []error{classified, exchanged} {
				if !errors.Is(err, cause) {
					t.Error("transport or cancellation cause was lost")
				}
				checkHistoryWireQuiet(t, err, marker, string(body))
				if got := fmt.Errorf("read history: %w", err).Error(); got != "read history: "+err.Error() {
					t.Error("wrapped transport diagnostic is not bounded")
				}
			}
		})
	}
	t.Run("cancellation wins over ambiguous response", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fake := &fakeHistoryExchange{answer: func(context.Context) historyExchangeResponse {
			cancel()
			return historyExchangeResponse{status: c.Status, body: body}
		}}
		page, err := exchangeHistoryPage(ctx, historyCaptureRequest(t, c, 5), 2, fake.exchange)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, errHistoryExchangeCanceled) || errors.Is(err, surface.ErrGone) {
			t.Errorf("expected cancellation without gone, got %v", err)
		}
		requireNoHistoryPage(t, "canceled exchange", page)
		checkHistoryWireQuiet(t, err, string(body))
	})
}
