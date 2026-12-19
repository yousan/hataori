package chat

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// limitLogHandler keeps every record with every attribute, including those
// added through WithAttrs and WithGroup, so a test can read all of them.
type limitLogHandler struct {
	mu      *sync.Mutex
	records *[]limitLogRecord
	attrs   []slog.Attr
	groups  []string
}

type limitLogRecord struct {
	level   slog.Level
	message string
	attrs   map[string]string
}

func newLimitLogHandler() *limitLogHandler {
	return &limitLogHandler{mu: new(sync.Mutex), records: new([]limitLogRecord)}
}

func (h *limitLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *limitLogHandler) Handle(_ context.Context, r slog.Record) error {
	rec := limitLogRecord{level: r.Level, message: r.Message, attrs: map[string]string{}}
	prefix := strings.Join(h.groups, ".")
	for _, a := range h.attrs {
		limitLogFlatten(rec.attrs, prefix, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		limitLogFlatten(rec.attrs, prefix, a)
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	*h.records = append(*h.records, rec)
	return nil
}

func limitLogFlatten(into map[string]string, prefix string, a slog.Attr) {
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			limitLogFlatten(into, key, g)
		}
		return
	}
	into[key] = v.String()
}

func (h *limitLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &c
}

func (h *limitLogHandler) WithGroup(name string) slog.Handler {
	c := *h
	c.groups = append(append([]string(nil), h.groups...), name)
	return &c
}

func (h *limitLogHandler) taken() []limitLogRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]limitLogRecord(nil), *h.records...)
}

const limitLogClient = "test-client"

// limitLogSecrets are planted in every field a scan sees that must never reach
// the log: bodies, authors, message and thread IDs, thread names, cursors and
// callback errors.
var limitLogSecrets = []string{
	"secret body", "secret-author-id", "secret-author-name", "secret-message-id",
	"secret-thread-a", "secret-thread-name", "secret-thread-cursor", "secret-message-cursor",
	"secret read error",
}

// assertLimitRecord checks the single record of a limited scan: only the
// allowed attributes, with exactly the expected values, and no planted secret
// anywhere in the record.
func assertLimitRecord(t *testing.T, rec limitLogRecord, reason, unsearched string) {
	t.Helper()
	want := map[string]string{"client": limitLogClient, "channel": "served", "reason": reason}
	for key, value := range rec.attrs {
		switch key {
		case "client", "channel", "reason":
			if value != want[key] {
				t.Errorf("attribute %s = %q, want %q", key, value, want[key])
			}
		case "unsearched":
			if !strings.Contains(value, unsearched) {
				t.Errorf("unsearched = %q, want it to say %q", value, unsearched)
			}
		default:
			t.Errorf("unexpected attribute %s = %q", key, value)
		}
	}
	for _, key := range []string{"client", "channel", "reason", "unsearched"} {
		if _, ok := rec.attrs[key]; !ok {
			t.Errorf("attribute %s missing: %v", key, rec.attrs)
		}
	}
	text := rec.message
	for key, value := range rec.attrs {
		text += "\n" + key + "=" + value
	}
	for _, secret := range limitLogSecrets {
		if strings.Contains(text, secret) {
			t.Errorf("record holds %q: %s", secret, text)
		}
	}
}

func TestLogCallScanLimitReportsOnlyBudgetReasons(t *testing.T) {
	for _, tc := range []struct {
		reason     string
		unsearched string // empty when no record is expected
	}{
		{"thread_budget", "older chat threads"},
		{"message_budget", "older messages of the thread being read and the threads after it"},
		{"exhausted", ""},
		{"read_failed", ""},
		{"unsafe", ""},
		{"progress", ""},
		{"invalid", ""},
		{"cancelled", ""},
		{"authorization", ""},
		{"", ""},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := newLimitLogHandler()
			status := callTraversalStatus{Unsearched: tc.reason != "exhausted", Exhausted: tc.reason == "exhausted", Reason: tc.reason}
			logCallScanLimit(slog.New(h), limitLogClient, "served", status)
			records := h.taken()
			if tc.unsearched == "" {
				if len(records) != 0 {
					t.Fatalf("reason %q wrote %d records: %+v", tc.reason, len(records), records)
				}
				return
			}
			if len(records) != 1 {
				t.Fatalf("reason %q wrote %d records, want 1: %+v", tc.reason, len(records), records)
			}
			assertLimitRecord(t, records[0], tc.reason, tc.unsearched)
		})
	}
}

func limitLogMessagePage(before string) surface.MessagePage {
	conv := surface.Conversation{Channel: "served", Thread: "secret-thread-a"}
	return surface.MessagePage{Type: surface.PublicThread, Before: before, Messages: []surface.HistoryMessage{{
		Ref:    surface.MessageRef{Conv: conv, ID: "secret-message-id"},
		Author: surface.Author{ID: "secret-author-id", Name: "secret-author-name"},
		Type:   surface.PublicThread,
		Text:   "secret body",
	}}}
}

func limitLogThreadPage() surface.ThreadPage {
	thread := traversalThread("secret-thread-a", false)
	thread.Name = "secret-thread-name"
	return surface.ThreadPage{Threads: []surface.ChatThread{thread}, Next: "secret-thread-cursor"}
}

func TestLogCallScanLimitOnceForEachLimitedScan(t *testing.T) {
	for _, tc := range []struct {
		name       string
		options    callScanOptions
		steps      []callScanStep
		reason     string
		unsearched string // empty when no record is expected
	}{
		{
			name:    "thread budget",
			options: callScanOptions{Channel: "served", Threads: 1, Messages: 10, Page: 1},
			steps: []callScanStep{
				{threads: true, threadPage: limitLogThreadPage()},
				{messagePage: limitLogMessagePage("")},
			},
			reason:     "thread_budget",
			unsearched: "older chat threads",
		},
		{
			name:    "message budget",
			options: callScanOptions{Channel: "served", Threads: 10, Messages: 1, Page: 1},
			steps: []callScanStep{
				{threads: true, threadPage: limitLogThreadPage()},
				{messagePage: limitLogMessagePage("secret-message-cursor")},
			},
			reason:     "message_budget",
			unsearched: "older messages of the thread being read and the threads after it",
		},
		{
			name:    "read failed",
			options: callScanOptions{Channel: "served", Threads: 10, Messages: 10, Page: 1},
			steps: []callScanStep{
				{threads: true, threadPage: limitLogThreadPage()},
				{err: errors.New("secret read error")},
			},
			reason: "read_failed",
		},
		{
			name:    "exhausted",
			options: callScanOptions{Channel: "served", Threads: 10, Messages: 10, Page: 1},
			steps: []callScanStep{
				{threads: true, threadPage: surface.ThreadPage{Threads: limitLogThreadPage().Threads}},
				{messagePage: limitLogMessagePage("")},
				{threads: true},
			},
			reason: "exhausted",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := scanReaderScript(t, tc.options, tc.steps)
			if result.Status.Reason != tc.reason {
				t.Fatalf("scan stopped with %+v, want %q", result.Status, tc.reason)
			}
			h := newLimitLogHandler()
			logCallScanLimit(slog.New(h), limitLogClient, tc.options.Channel, result.Status)
			records := h.taken()
			if tc.unsearched == "" {
				if len(records) != 0 {
					t.Fatalf("%s wrote %d records: %+v", tc.reason, len(records), records)
				}
				return
			}
			if len(records) != 1 {
				t.Fatalf("one limited scan wrote %d records, want 1: %+v", len(records), records)
			}
			assertLimitRecord(t, records[0], tc.reason, tc.unsearched)
		})
	}
}
