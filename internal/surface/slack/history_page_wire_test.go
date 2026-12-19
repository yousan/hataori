package slack

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type historyWireCapture struct {
	Request struct {
		Method string                     `json:"method"`
		Body   map[string]json.RawMessage `json:"body"`
	} `json:"request"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func loadHistoryWireCapture(t *testing.T, name string) historyWireCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var capture historyWireCapture
	if err := json.Unmarshal(data, &capture); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if capture.Status != 200 || len(capture.Body) == 0 {
		t.Fatalf("%s: unexpected capture status %d", name, capture.Status)
	}
	return capture
}

// Each chain is one recorded run's pages in request order.
var historyWireChains = map[string][]string{
	"bot replies": {
		"bot-2026-11-28/00030-replies-1.json",
		"bot-2026-11-28/00031-replies-2.json",
	},
	"bot history": {
		"bot-2026-11-28/00032-history-1.json",
		"bot-2026-11-28/00033-history-2.json",
	},
	"formats replies": {
		"formats-2026-11-28/00033-format-replies-1.json",
		"formats-2026-11-28/00034-format-replies-2.json",
	},
	"formats history": {
		"formats-2026-11-28/00035-format-history-1.json",
		"formats-2026-11-28/00036-format-history-2.json",
		"formats-2026-11-28/00037-format-history-3.json",
	},
}

func historyWireRequestCursor(t *testing.T, capture historyWireCapture) string {
	t.Helper()
	raw, present := capture.Request.Body["cursor"]
	if !present {
		return ""
	}
	var cursor string
	if err := json.Unmarshal(raw, &cursor); err != nil || cursor == "" {
		t.Fatalf("captured request cursor %s is not a non-empty string", raw)
	}
	return cursor
}

func TestDecodeHistoryPageWireFollowsCapturedChains(t *testing.T) {
	for name, files := range historyWireChains {
		t.Run(name, func(t *testing.T) {
			var first historyWireCapture
			next := ""
			for i, file := range files {
				capture := loadHistoryWireCapture(t, file)
				if i == 0 {
					first = capture
				}
				// The cursor a request sends is the one the previous page returned,
				// and it is scoped to an otherwise unchanged request.
				if got := historyWireRequestCursor(t, capture); got != next {
					t.Fatalf("%s: request cursor %q, previous page returned %q", file, got, next)
				}
				scope := maps.Clone(capture.Request.Body)
				delete(scope, "cursor")
				if capture.Request.Method != first.Request.Method || !maps.EqualFunc(scope, first.Request.Body, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
					t.Fatalf("%s: request scope changed within the chain", file)
				}

				page, err := decodeHistoryPageWire(capture.Body)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				var recorded struct {
					Messages []json.RawMessage `json:"messages"`
					HasMore  bool              `json:"has_more"`
					Metadata *struct {
						NextCursor string `json:"next_cursor"`
					} `json:"response_metadata"`
				}
				if err := json.Unmarshal(capture.Body, &recorded); err != nil {
					t.Fatal(err)
				}
				// Messages come back byte for byte, in service order, with nothing
				// dropped, merged or reordered (pages overlap on the thread root).
				if len(page.Messages) != len(recorded.Messages) || len(page.Messages) == 0 {
					t.Fatalf("%s: %d messages, recorded %d", file, len(page.Messages), len(recorded.Messages))
				}
				for j := range page.Messages {
					if !bytes.Equal(page.Messages[j], recorded.Messages[j]) {
						t.Fatalf("%s: message %d changed:\n%s\nrecorded:\n%s", file, j, page.Messages[j], recorded.Messages[j])
					}
				}

				last := i == len(files)-1
				if last {
					if recorded.HasMore || recorded.Metadata != nil {
						t.Fatalf("%s: capture is not the recorded terminal page", file)
					}
					if page.Next != "" {
						t.Fatalf("%s: terminal page returned cursor %q", file, page.Next)
					}
				} else {
					if !recorded.HasMore || recorded.Metadata == nil || page.Next != recorded.Metadata.NextCursor || page.Next == "" {
						t.Fatalf("%s: next cursor %q, recorded %+v", file, page.Next, recorded.Metadata)
					}
				}
				next = page.Next
			}
		})
	}
}

func TestDecodeHistoryPageWireKeepsTimestampsAndMetadataText(t *testing.T) {
	// Every recorded timestamp and the recorded metadata appear verbatim.
	for _, file := range []string{
		"bot-2026-11-28/00030-replies-1.json",
		"bot-2026-11-28/00033-history-2.json",
		"formats-2026-11-28/00035-format-history-1.json",
		"formats-2026-11-28/00036-format-history-2.json",
	} {
		capture := loadHistoryWireCapture(t, file)
		page, err := decodeHistoryPageWire(capture.Body)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, message := range page.Messages {
			var fields struct {
				TS          string          `json:"ts"`
				ThreadTS    string          `json:"thread_ts"`
				LatestReply string          `json:"latest_reply"`
				Edited      json.RawMessage `json:"edited"`
				Metadata    json.RawMessage `json:"metadata"`
			}
			if err := json.Unmarshal(message, &fields); err != nil {
				t.Fatal(err)
			}
			for _, stamp := range []string{fields.TS, fields.ThreadTS, fields.LatestReply} {
				if stamp != "" && !bytes.Contains(capture.Body, []byte(`"`+stamp+`"`)) {
					t.Fatalf("%s: timestamp %q not in the recorded body", file, stamp)
				}
			}
			for _, nested := range []json.RawMessage{fields.Edited, fields.Metadata} {
				if len(nested) != 0 && !bytes.Contains(capture.Body, nested) {
					t.Fatalf("%s: nested object %s not in the recorded body", file, nested)
				}
			}
		}
	}

	// In-memory adversarial page: values a float64 or a bounded integer would
	// round must survive unchanged.
	message := `{"ts":"1000000005.2388491234567890123","edited":{"ts":"1000000009.000000"},` +
		`"metadata":{"event_type":"t","event_payload":{"n":123456789012345678901234567890,"f":0.1000000000000000055511151231257827,"e":1e400}}}`
	page, err := decodeHistoryPageWire([]byte(`{"ok":true,"messages":[` + message + `],"has_more":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || string(page.Messages[0]) != message {
		t.Fatalf("precision lost: %s", page.Messages)
	}
}

func TestDecodeHistoryPageWireOwnsItsResult(t *testing.T) {
	for _, files := range historyWireChains {
		for _, file := range files {
			buf := bytes.Clone(loadHistoryWireCapture(t, file).Body)
			page, err := decodeHistoryPageWire(buf)
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			want := historyWirePage{Next: page.Next}
			for _, message := range page.Messages {
				want.Messages = append(want.Messages, bytes.Clone(message))
			}
			// Reuse the input buffer for another response.
			for i := range buf {
				buf[i] = ' '
			}
			copy(buf, `{"ok":false}`)
			if page.Next != want.Next || len(page.Messages) != len(want.Messages) {
				t.Fatalf("%s: page changed with its input", file)
			}
			for i := range page.Messages {
				if !bytes.Equal(page.Messages[i], want.Messages[i]) {
					t.Fatalf("%s: message %d changed with its input", file, i)
				}
			}
			// Messages do not share memory with one another either.
			if len(page.Messages) > 1 {
				for i := range page.Messages[0] {
					page.Messages[0][i] = ' '
				}
				_ = append(page.Messages[0], make([]byte, 64)...)
				if !bytes.Equal(page.Messages[1], want.Messages[1]) {
					t.Fatalf("%s: messages share memory", file)
				}
			}
		}
	}
}

func TestDecodeHistoryPageWireRefusesCapturedErrors(t *testing.T) {
	for file, code := range map[string]string{
		"bot-2026-11-28/00034-missing-thread.json": "thread_not_found",
		"bot-2026-11-28/00035-no-bot-history.json": "channel_not_found",
	} {
		_, err := decodeHistoryPageWire(loadHistoryWireCapture(t, file).Body)
		if err == nil || !strings.Contains(err.Error(), code) {
			t.Fatalf("%s: error %v, want %q", file, err, code)
		}
	}
}

// historyWireMutation re-encodes a captured body with in-memory changes.
func historyWireMutation(t *testing.T, file string, change func(map[string]json.RawMessage)) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(loadHistoryWireCapture(t, file).Body, &fields); err != nil {
		t.Fatal(err)
	}
	change(fields)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecodeHistoryPageWireAdversarialMutations(t *testing.T) {
	const (
		morePage  = "bot-2026-11-28/00032-history-1.json"            // has_more true, is_limited false
		finalPage = "formats-2026-11-28/00037-format-history-3.json" // has_more false, no response_metadata
		replyPage = "bot-2026-11-28/00031-replies-2.json"            // has_more false, no is_limited
	)
	set := func(key, value string) func(map[string]json.RawMessage) {
		return func(fields map[string]json.RawMessage) { fields[key] = json.RawMessage(value) }
	}
	drop := func(key string) func(map[string]json.RawMessage) {
		return func(fields map[string]json.RawMessage) { delete(fields, key) }
	}
	refused := []struct {
		name   string
		file   string
		change func(map[string]json.RawMessage)
	}{
		{"in-memory: continuation page without has_more", morePage, drop("has_more")},
		{"in-memory: final page without has_more", finalPage, drop("has_more")},
		{"in-memory: has_more as a string", morePage, set("has_more", `"true"`)},
		{"in-memory: has_more null", finalPage, set("has_more", `null`)},
		{"in-memory: has_more without response_metadata", morePage, drop("response_metadata")},
		{"in-memory: final page turned into has_more", finalPage, set("has_more", `true`)},
		{"in-memory: has_more with empty metadata", morePage, set("response_metadata", `{}`)},
		{"in-memory: has_more with empty cursor", morePage, set("response_metadata", `{"next_cursor":""}`)},
		{"in-memory: has_more with numeric cursor", morePage, set("response_metadata", `{"next_cursor":17}`)},
		{"in-memory: has_more with null metadata", morePage, set("response_metadata", `null`)},
		{"in-memory: final page with a cursor", finalPage, set("response_metadata", `{"next_cursor":"opaque-99"}`)},
		{"in-memory: final reply page with a cursor", replyPage, set("response_metadata", `{"next_cursor":"opaque-99"}`)},
		{"in-memory: continuation page marked final", morePage, set("has_more", `false`)},
		{"in-memory: limited page", morePage, set("is_limited", `true`)},
		{"in-memory: limited final page", finalPage, set("is_limited", `true`)},
		{"in-memory: limited reply page", replyPage, set("is_limited", `true`)},
		{"in-memory: is_limited as a string", finalPage, set("is_limited", `"false"`)},
		{"in-memory: without ok", finalPage, drop("ok")},
		{"in-memory: ok false", finalPage, set("ok", `false`)},
		{"in-memory: ok as a string", finalPage, set("ok", `"true"`)},
		{"in-memory: without messages", finalPage, drop("messages")},
		{"in-memory: null messages", finalPage, set("messages", `null`)},
		{"in-memory: messages object", finalPage, set("messages", `{}`)},
		{"in-memory: non-object message", finalPage, set("messages", `[1]`)},
		{"in-memory: null message", finalPage, set("messages", `[null]`)},
	}
	for _, tc := range refused {
		body := historyWireMutation(t, tc.file, tc.change)
		if page, err := decodeHistoryPageWire(body); err == nil {
			t.Errorf("%s: accepted as %d messages, next %q", tc.name, len(page.Messages), page.Next)
		}
	}

	accepted := []struct {
		name   string
		file   string
		change func(map[string]json.RawMessage)
	}{
		{"in-memory: final page with empty cursor", finalPage, set("response_metadata", `{"next_cursor":""}`)},
		{"in-memory: final page with cursorless metadata", replyPage, set("response_metadata", `{"warnings":["w"]}`)},
		{"in-memory: final page without messages left", finalPage, set("messages", `[]`)},
	}
	for _, tc := range accepted {
		page, err := decodeHistoryPageWire(historyWireMutation(t, tc.file, tc.change))
		if err != nil || page.Next != "" {
			t.Errorf("%s: next %q, error %v", tc.name, page.Next, err)
		}
	}
}

func TestDecodeHistoryPageWireRefusesMalformedText(t *testing.T) {
	for _, file := range []string{
		"bot-2026-11-28/00031-replies-2.json",
		"formats-2026-11-28/00037-format-history-3.json",
	} {
		body := loadHistoryWireCapture(t, file).Body
		// In-memory: every truncation of a recorded final page.
		for n := range len(body) {
			if _, err := decodeHistoryPageWire(body[:n]); err == nil {
				t.Fatalf("%s: accepted truncation at %d of %d", file, n, len(body))
			}
		}
		// In-memory: trailing data and repeated fields.
		for name, mutated := range map[string]string{
			"trailing object":      string(body) + `{}`,
			"trailing text":        string(body) + `x`,
			"extra closing brace":  string(body) + `}`,
			"repeated has_more":    `{"has_more":true,` + string(body[1:]),
			"repeated ok":          `{"ok":false,` + string(body[1:]),
			"repeated next_cursor": `{"response_metadata":{"next_cursor":"opaque-99","next_cursor":""},` + string(body[1:]),
		} {
			if _, err := decodeHistoryPageWire([]byte(mutated)); err == nil {
				t.Errorf("%s: accepted %s", file, name)
			}
		}
	}
	for _, body := range []string{"", " ", "null", "[]", `"ok"`, "{", `{"ok":true,"has_more":false,"messages":[]`} {
		if _, err := decodeHistoryPageWire([]byte(body)); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
}
