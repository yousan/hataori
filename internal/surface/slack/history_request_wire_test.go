package slack

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// historyRequestCapture is the part of one recorded HTTP exchange this test
// reads: the logical request the recorder sent and the raw response body.
type historyRequestCapture struct {
	Request struct {
		Method string                     `json:"method"`
		Body   map[string]json.RawMessage `json:"body"`
	} `json:"request"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func loadHistoryRequestCapture(t *testing.T, name string) historyRequestCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var capture historyRequestCapture
	if err := json.Unmarshal(data, &capture); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if capture.Status != 200 || capture.Request.Method == "" || len(capture.Request.Body) == 0 {
		t.Fatalf("%s: not a recorded history request", name)
	}
	return capture
}

// form converts the recorded logical body into the form the recorder sent:
// testdata/capture.py writes strings as they are, numbers as their decimal
// text and booleans as JSON, all application/x-www-form-urlencoded.
func (c historyRequestCapture) form(t *testing.T) url.Values {
	t.Helper()
	form := url.Values{}
	for key, raw := range c.Request.Body {
		var value string
		switch {
		case string(raw) == "true" || string(raw) == "false":
			value = string(raw)
		case len(raw) > 0 && raw[0] == '"':
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatalf("recorded %s: %v", key, err)
			}
		default:
			var n json.Number
			if err := json.Unmarshal(raw, &n); err != nil {
				t.Fatalf("recorded %s is %s, not a string, number or boolean", key, raw)
			}
			value = n.String()
		}
		form.Set(key, value)
	}
	return form
}

func (c historyRequestCapture) field(t *testing.T, key string) string {
	t.Helper()
	return c.form(t).Get(key)
}

func historyRequestForm(t *testing.T, wire historyWireRequest) url.Values {
	t.Helper()
	form, err := url.ParseQuery(string(wire.Body))
	if err != nil {
		t.Fatalf("encoded body %q: %v", wire.Body, err)
	}
	for key, values := range form {
		if len(values) != 1 {
			t.Fatalf("encoded body repeats %s: %q", key, wire.Body)
		}
	}
	return form
}

// The recorded runs read with a page size of two.
const historyRequestCapturedPageLimit = 2

// Each sequence is one recorded run's pages, in request order, read in that
// run's own placeholder identity space.
var historyRequestSequences = []struct {
	name   string
	thread bool
	files  []string
}{
	{"bot replies", true, []string{
		"bot-2026-11-28/00030-replies-1.json",
		"bot-2026-11-28/00031-replies-2.json",
	}},
	{"bot history", false, []string{
		"bot-2026-11-28/00032-history-1.json",
		"bot-2026-11-28/00033-history-2.json",
	}},
}

func TestEncodeHistoryRequestWireMatchesCapturedSequences(t *testing.T) {
	for _, seq := range historyRequestSequences {
		t.Run(seq.name, func(t *testing.T) {
			first := loadHistoryRequestCapture(t, seq.files[0])
			// The conversation and After come from the first recorded request and
			// stay unchanged for the whole sequence.
			conv := surface.Conversation{Channel: first.field(t, "channel")}
			if seq.thread {
				conv.Thread = first.field(t, "ts")
			}
			after := first.field(t, "oldest")
			if conv.Channel == "" || after == "" || seq.thread != (conv.Thread != "") {
				t.Fatalf("%s: recorded request lacks its conversation or oldest", seq.files[0])
			}
			// A budget larger than the recorded pages, spent by each page's
			// recorded messages, as readHistory spends it.
			remaining, continuation := 5, ""
			for i, file := range seq.files {
				capture := loadHistoryRequestCapture(t, file)
				req := historyReadRequest{Conv: conv, After: after, Continuation: continuation, Limit: remaining}
				wire, err := encodeHistoryRequestWire(req, historyRequestCapturedPageLimit)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				if wire.Method != capture.Request.Method {
					t.Fatalf("%s: method %q, recorded %q", file, wire.Method, capture.Request.Method)
				}
				if got, want := historyRequestForm(t, wire), capture.form(t); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: body\n%v\nrecorded\n%v", file, got, want)
				}
				if i > 0 && continuation == "" {
					t.Fatalf("%s: later page sent without a continuation", file)
				}
				page, err := decodeHistoryPageWire(capture.Body)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				remaining -= len(page.Messages)
				continuation = page.Next
			}
			if continuation != "" {
				t.Fatalf("%s: sequence did not end on its recorded final page", seq.name)
			}
		})
	}
}

func TestEncodeHistoryRequestWireSelectsMethodByConversation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		conv   surface.Conversation
		method string
		ts     bool
	}{
		{"thread reads replies", surface.Conversation{Channel: "C0000000004", Thread: "1000000002.464549"}, "conversations.replies", true},
		{"channel reads history", surface.Conversation{Channel: "C0000000004"}, "conversations.history", false},
		{"direct conversation reads history", surface.Conversation{Channel: "D0000000001"}, "conversations.history", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := encodeHistoryRequestWire(historyReadRequest{Conv: tc.conv, After: "1000000000.000049", Limit: 2}, 2)
			if err != nil {
				t.Fatal(err)
			}
			form := historyRequestForm(t, wire)
			if wire.Method != tc.method {
				t.Fatalf("method %q, want %q", wire.Method, tc.method)
			}
			if _, has := form["ts"]; has != tc.ts {
				t.Fatalf("ts present %v, want %v: %v", has, tc.ts, form)
			}
			if tc.ts && form.Get("ts") != tc.conv.Thread {
				t.Fatalf("ts %q, want root %q", form.Get("ts"), tc.conv.Thread)
			}
			if form.Get("channel") != tc.conv.Channel || form.Get("include_all_metadata") != "true" {
				t.Fatalf("body %v", form)
			}
		})
	}
}

func TestEncodeHistoryRequestWirePreservesCursorAndRootExactly(t *testing.T) {
	// Valid under the cursor contract but not in canonical form, so any
	// reformatting shows; the continuation contains form-special bytes.
	req := historyReadRequest{
		Conv:         surface.Conversation{Channel: "C0000000004", Thread: "01000000002.4645490"},
		After:        "001000000000.000049000",
		Continuation: "dXNlcjpVMDYxTkZUVDI=&cursor=x+y /%",
		Limit:        2,
	}
	wire, err := encodeHistoryRequestWire(req, 2)
	if err != nil {
		t.Fatal(err)
	}
	form := historyRequestForm(t, wire)
	if got := form.Get("oldest"); got != req.After {
		t.Fatalf("oldest %q, want exact %q", got, req.After)
	}
	if got := form.Get("ts"); got != req.Conv.Thread {
		t.Fatalf("ts %q, want exact root %q", got, req.Conv.Thread)
	}
	if got := form.Get("cursor"); got != req.Continuation {
		t.Fatalf("cursor %q, want opaque %q", got, req.Continuation)
	}
	if got := form.Get("channel"); got != req.Conv.Channel {
		t.Fatalf("channel %q, want %q", got, req.Conv.Channel)
	}
}

func TestEncodeHistoryRequestWireOmitsAbsentContinuationAndInitialCursor(t *testing.T) {
	wire, err := encodeHistoryRequestWire(historyReadRequest{Conv: surface.Conversation{Channel: "C0000000004"}, Limit: 3}, 2)
	if err != nil {
		t.Fatalf("initial cursor refused: %v", err)
	}
	form := historyRequestForm(t, wire)
	want := url.Values{"channel": {"C0000000004"}, "limit": {"2"}, "include_all_metadata": {"true"}}
	if !reflect.DeepEqual(form, want) {
		t.Fatalf("body %v, want %v", form, want)
	}
}

func TestEncodeHistoryRequestWireLimitNeverExceedsBudget(t *testing.T) {
	conv := surface.Conversation{Channel: "C0000000004"}
	for _, tc := range []struct {
		name            string
		remaining, page int
		want            string
	}{
		{"budget below page size", 1, 2, "1"},
		{"budget equals page size", 2, 2, "2"},
		{"page size below budget", 7, 2, "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := encodeHistoryRequestWire(historyReadRequest{Conv: conv, After: "1000000000.000049", Limit: tc.remaining}, tc.page)
			if err != nil {
				t.Fatal(err)
			}
			if got := historyRequestForm(t, wire).Get("limit"); got != tc.want {
				t.Fatalf("limit %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEncodeHistoryRequestWireRefusesInvalidRequests(t *testing.T) {
	valid := historyReadRequest{
		Conv:         surface.Conversation{Channel: "C0000000004", Thread: "1000000002.464549"},
		After:        "1000000000.000049",
		Continuation: "opaque-20",
		Limit:        2,
	}
	if _, err := encodeHistoryRequestWire(valid, 2); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*historyReadRequest)
		page   int
	}{
		{"negative: empty channel", func(r *historyReadRequest) { r.Conv.Channel = "" }, 2},
		{"negative: invalid UTF-8 channel", func(r *historyReadRequest) { r.Conv.Channel = "C\xff" }, 2},
		{"negative: invalid UTF-8 thread root", func(r *historyReadRequest) { r.Conv.Thread = "1000000002.\xff" }, 2},
		{"negative: invalid UTF-8 cursor", func(r *historyReadRequest) { r.After = "1000000000.\xff" }, 2},
		{"negative: invalid UTF-8 continuation", func(r *historyReadRequest) { r.Continuation = "opaque-\xff" }, 2},
		{"negative: cursor without fraction", func(r *historyReadRequest) { r.After = "1000000000" }, 2},
		{"negative: cursor without seconds", func(r *historyReadRequest) { r.After = ".000049" }, 2},
		{"negative: cursor with trailing dot", func(r *historyReadRequest) { r.After = "1000000000." }, 2},
		{"negative: signed cursor", func(r *historyReadRequest) { r.After = "-1000000000.000049" }, 2},
		{"negative: cursor with space", func(r *historyReadRequest) { r.After = " 1000000000.000049" }, 2},
		{"negative: word cursor", func(r *historyReadRequest) { r.After = "latest" }, 2},
		{"negative: thread root without fraction", func(r *historyReadRequest) { r.Conv.Thread = "1000000002" }, 2},
		{"negative: thread root with exponent", func(r *historyReadRequest) { r.Conv.Thread = "1e9.5" }, 2},
		{"negative: zero budget", func(r *historyReadRequest) { r.Limit = 0 }, 2},
		{"negative: negative budget", func(r *historyReadRequest) { r.Limit = -1 }, 2},
		{"negative: zero page size", func(r *historyReadRequest) {}, 0},
		{"negative: negative page size", func(r *historyReadRequest) {}, -2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := valid
			tc.change(&req)
			wire, err := encodeHistoryRequestWire(req, tc.page)
			if err == nil {
				t.Fatalf("accepted %+v as %q %q", req, wire.Method, wire.Body)
			}
			if wire.Method != "" || wire.Body != nil {
				t.Fatalf("refusal returned a request: %q %q", wire.Method, wire.Body)
			}
			if strings.Contains(err.Error(), "opaque-") {
				t.Fatalf("error repeats the continuation: %v", err)
			}
		})
	}
}
