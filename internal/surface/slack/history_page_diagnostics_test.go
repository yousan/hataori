package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// All variants below are adversarial in-memory mutations of committed captures,
// not additional Slack recordings. The private marker is synthetic test data.
func TestHistoryPageDiagnostics(t *testing.T) {
	const marker = "history-page-private-2814"
	for _, file := range []string{
		"bot-2026-11-28/00032-history-1.json",
		"bot-2026-11-28/00030-replies-1.json",
	} {
		t.Run(file, func(t *testing.T) {
			capture := loadHistoryRequestCapture(t, file)
			body := bytes.TrimSpace(capture.Body)
			set := func(key, value string) []byte {
				return replaceHistoryWireField(t, body, key, json.RawMessage(value))
			}
			apiError := set("ok", "false")
			apiError = replaceHistoryWireField(t, apiError, "error", json.RawMessage(`"`+strings.Repeat(marker, 256)+`"`))
			duplicate := `"` + strings.Repeat(marker, 256) + `":true,`
			messages, cursor := capturedHistoryPage(t, body)
			cases := []struct {
				name string
				body []byte
				want string
			}{
				{"private API error", apiError, "slack: history page error"},
				{"private duplicate field", []byte(`{` + duplicate + duplicate + string(body[1:])), "slack: history page: repeated object field"},
				{"private duplicate metadata field", set("response_metadata", `{`+duplicate+duplicate+`"next_cursor":"`+marker+`"}`), "slack: history page response_metadata: repeated object field"},
				{"invalid opening token", append([]byte(marker), body...), "slack: history page: invalid JSON object"},
				{"invalid key escape", []byte(`{"` + marker + `\h":true,` + string(body[1:])), "slack: history page: invalid JSON object"},
				{"invalid value escape", []byte(`{"private":"\` + marker + `",` + string(body[1:])), "slack: history page: invalid JSON object"},
				{"truncated page", body[:len(body)-1], "slack: history page: invalid JSON object"},
				{"trailing private text", append(bytes.Clone(body), []byte(marker)...), "slack: history page: data after the JSON object"},
				{"non-object metadata", set("response_metadata", `"`+marker+`"`), "slack: history page response_metadata: not a JSON object"},
				{"limited page", set("is_limited", "true"), "slack: history page is limited"},
				{"contradictory cursor", set("has_more", "false"), "slack: final history page carries a next cursor"},
				{"partial messages", set("messages", `[`+string(messages[0])+`,null]`), "slack: history page message is not an object"},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					forbidden := []string{marker, cursor}
					for _, message := range messages {
						forbidden = append(forbidden, string(message))
						var captured struct{ Text string }
						if err := json.Unmarshal(message, &captured); err != nil {
							t.Fatal(err)
						}
						forbidden = append(forbidden, captured.Text)
					}
					var parsed any
					if parserErr := json.Unmarshal(tc.body, &parsed); parserErr != nil {
						forbidden = append(forbidden, parserErr.Error())
					}
					page, err := decodeHistoryPageWire(tc.body)
					requireNoHistoryPage(t, tc.name, page)
					if err != nil && err.Error() != tc.want {
						t.Errorf("expected fixed decoder diagnostic %q", tc.want)
					}
					checkHistoryPageDiagnosticChain(t, err, forbidden...)

					fake := &fakeHistoryExchange{resp: historyExchangeResponse{status: capture.Status, body: tc.body}}
					page, err = exchangeHistoryPage(context.Background(), historyCaptureRequest(t, capture, 20), historyRequestCapturedPageLimit, fake.exchange)
					requireNoHistoryPage(t, tc.name, page)
					if fake.calls != 1 {
						t.Fatalf("exchange called %d times, want 1", fake.calls)
					}
					checkHistoryPageDiagnosticChain(t, err, forbidden...)
				})
			}
		})
	}
}

// Check caller-visible formatting and every public unwrap branch, so hiding
// parser detail in Error alone cannot satisfy the privacy contract.
func checkHistoryPageDiagnosticChain(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected failure")
	}
	if errors.Is(err, surface.ErrGone) {
		t.Error("page decode failure was reclassified as gone")
	}
	var syntax *json.SyntaxError
	var valueType *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &valueType) {
		t.Error("diagnostic retains a raw JSON parser error")
	}
	var walk func(error)
	walk = func(current error) {
		for _, format := range []string{"%s", "%v", "%+v", "%#v", "%q"} {
			text := fmt.Sprintf(format, current)
			if len(text) > 200 {
				t.Errorf("diagnostic %s is not bounded (%d bytes)", format, len(text))
			}
			for i, private := range forbidden {
				if private != "" && strings.Contains(text, private) {
					t.Errorf("diagnostic %s reveals forbidden value #%d", format, i)
				}
			}
		}
		switch e := current.(type) {
		case interface{ Unwrap() []error }:
			for _, cause := range e.Unwrap() {
				if cause != nil {
					walk(cause)
				}
			}
		case interface{ Unwrap() error }:
			if cause := e.Unwrap(); cause != nil {
				walk(cause)
			}
		}
	}
	walk(err)
}
