package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// historyProjectionRawBound covers every captured page: a replies page with
// limit 2 also carries the thread root.
const historyProjectionRawBound = 3

// historyCaptureConversation is the conversation a captured request read.
func historyCaptureConversation(t *testing.T, capture historyWireCapture) surface.Conversation {
	t.Helper()
	var conv surface.Conversation
	if err := json.Unmarshal(capture.Request.Body["channel"], &conv.Channel); err != nil || conv.Channel == "" {
		t.Fatalf("captured request without a channel: %v", err)
	}
	if capture.Request.Method == "conversations.replies" {
		if err := json.Unmarshal(capture.Request.Body["ts"], &conv.Thread); err != nil || conv.Thread == "" {
			t.Fatalf("captured replies request without a thread: %v", err)
		}
	}
	return conv
}

// historyIdentityProjection is a test-local projector. Only the timestamp and
// the text are service observations, copied as recorded. The author is a
// synthetic normalized fact: author admission is not part of the projection.
func historyIdentityProjection(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
	var observed struct {
		TS   string `json:"ts"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(message, &observed); err != nil || observed.TS == "" {
		return surface.Inbound{}, false, errors.New("test projector: message without a ts")
	}
	return surface.Inbound{
		Ref:    surface.MessageRef{Conv: conv, ID: observed.TS},
		Cursor: observed.TS,
		Text:   observed.Text,
		Author: surface.Author{Kind: surface.Webhook, ID: "synthetic-author", Name: "synthetic"},
	}, true, nil
}

// historyRecordedMessages are a captured page's messages as recorded.
func historyRecordedMessages(t *testing.T, capture historyWireCapture) []json.RawMessage {
	t.Helper()
	var recorded struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(capture.Body, &recorded); err != nil {
		t.Fatal(err)
	}
	return recorded.Messages
}

// historyCaptureReader serves a captured chain through projectHistoryPage.
// page i's projector comes from project(i); body may change a page in memory.
func historyCaptureReader(t *testing.T, files []string, calls *int, project func(int) historyMessageProjector, body func(int, []byte) []byte) historyPageReader {
	return func(_ context.Context, req historyReadRequest) (historyReadPage, error) {
		i := *calls
		*calls++
		if i >= len(files) {
			t.Fatalf("read past the captured chain")
		}
		capture := loadHistoryWireCapture(t, files[i])
		if got, want := req.Continuation, historyWireRequestCursor(t, capture); got != want {
			t.Fatalf("%s: continuation %q, captured request sent %q", files[i], got, want)
		}
		if req.Conv != historyCaptureConversation(t, capture) {
			t.Fatalf("%s: request for %+v", files[i], req.Conv)
		}
		raw := bytes.Clone(capture.Body)
		if body != nil {
			raw = body(i, raw)
		}
		return projectHistoryPage(req, raw, historyProjectionRawBound, project(i))
	}
}

func TestProjectHistoryPageReplaysCapturedChains(t *testing.T) {
	// Exact recorded timestamp strings, oldest first, each once.
	want := map[string][]string{
		"bot replies":     {"1000000002.464549", "1000000006.615329", "1000000008.012749"},
		"bot history":     {"1000000002.464549", "1000000003.840689", "1000000005.238849"},
		"formats replies": {"1000000002.485449", "1000000009.370349", "1000000010.764869", "1000000013.552179"},
		"formats history": {"1000000002.485449", "1000000003.863669", "1000000005.248549", "1000000006.627819", "1000000008.000409"},
	}
	for name, files := range historyWireChains {
		t.Run(name, func(t *testing.T) {
			conv := historyCaptureConversation(t, loadHistoryWireCapture(t, files[0]))
			calls := 0
			project := func(i int) historyMessageProjector {
				recorded := historyRecordedMessages(t, loadHistoryWireCapture(t, files[i]))
				n := 0
				return func(gotConv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
					if gotConv != conv {
						t.Fatalf("%s: projector got %+v, want %+v", files[i], gotConv, conv)
					}
					// Service order, byte for byte, in independent buffers: clobbering
					// one message never reaches the next.
					if n >= len(recorded) || !bytes.Equal(message, recorded[n]) {
						t.Fatalf("%s: projected message %d is not the recorded one:\n%s", files[i], n, message)
					}
					n++
					msg, include, err := historyIdentityProjection(gotConv, message)
					for j := range message {
						message[j] = ' '
					}
					return msg, include, err
				}
			}
			got, err := readHistory(context.Background(), conv, "", 8, 16, historyCaptureReader(t, files, &calls, project, nil))
			if err != nil || !got.Complete || calls != len(files) {
				t.Fatalf("history = %+v, %v; calls = %d", got, err, calls)
			}
			var stamps []string
			for _, msg := range got.Messages {
				if msg.Ref.ID != msg.Cursor || msg.Ref.Conv != conv {
					t.Fatalf("message %+v", msg)
				}
				stamps = append(stamps, msg.Cursor)
			}
			if !slices.Equal(stamps, want[name]) {
				t.Fatalf("timestamps %q, want %q", stamps, want[name])
			}
		})
	}
}

func TestProjectHistoryPageLaterPageFailureLeavesNoResult(t *testing.T) {
	fail := map[string]struct {
		project historyMessageProjector
		body    func([]byte) []byte
	}{
		"projector error": {project: func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
			return surface.Inbound{}, false, errors.New("projector refused")
		}},
		"foreign target": {project: func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
			msg, include, err := historyIdentityProjection(conv, message)
			msg.Ref.Conv.Channel = "foreign"
			return msg, include, err
		}},
		"in-memory: malformed page": {body: func(body []byte) []byte { return body[:len(body)-1] }},
		"in-memory: raw limit overflow": {body: func(body []byte) []byte {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			var messages []json.RawMessage
			if err := json.Unmarshal(fields["messages"], &messages); err != nil {
				t.Fatal(err)
			}
			for len(messages) <= historyProjectionRawBound {
				messages = append(messages, messages[0])
			}
			fields["messages"], _ = json.Marshal(messages)
			out, _ := json.Marshal(fields)
			return out
		}},
	}
	for chain, files := range historyWireChains {
		last := len(files) - 1
		for name, f := range fail {
			t.Run(chain+"/"+name, func(t *testing.T) {
				conv := historyCaptureConversation(t, loadHistoryWireCapture(t, files[0]))
				calls := 0
				project := func(i int) historyMessageProjector {
					if i == last && f.project != nil {
						return f.project
					}
					return historyIdentityProjection
				}
				body := func(i int, body []byte) []byte {
					if i == last && f.body != nil {
						return f.body(body)
					}
					return body
				}
				got, err := readHistory(context.Background(), conv, "", 8, 16, historyCaptureReader(t, files, &calls, project, body))
				if err == nil || got.Complete || got.Messages != nil || calls != len(files) {
					t.Fatalf("history = %+v, %v; calls = %d", got, err, calls)
				}
			})
		}
	}
}

func TestProjectHistoryPageBoundsRawMessagesBeforeProjecting(t *testing.T) {
	capture := loadHistoryWireCapture(t, "bot-2026-11-28/00030-replies-1.json") // 3 messages
	req := historyReadRequest{Conv: historyCaptureConversation(t, capture), Limit: 16}
	for _, include := range []bool{true, false} {
		calls := 0
		project := func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
			calls++
			msg, _, err := historyIdentityProjection(conv, message)
			return msg, include, err
		}
		// Omitting every message must not hide that the page is over the bound.
		for _, bound := range []int{2, 1, 0, -1} {
			page, err := projectHistoryPage(req, capture.Body, bound, project)
			if err == nil || page.Messages != nil || page.Next != "" || calls != 0 {
				t.Fatalf("bound %d, include %v: page %+v, %v; projector calls %d", bound, include, page, err, calls)
			}
		}
		page, err := projectHistoryPage(req, capture.Body, 3, project)
		if err != nil || page.Next != "opaque-20" || calls != 3 || (len(page.Messages) == 3) != include {
			t.Fatalf("at the bound, include %v: page %+v, %v; projector calls %d", include, page, err, calls)
		}
	}
}

func TestProjectHistoryPageRefusesForeignTarget(t *testing.T) {
	for _, file := range []string{
		"bot-2026-11-28/00030-replies-1.json",
		"formats-2026-11-28/00035-format-history-1.json",
	} {
		capture := loadHistoryWireCapture(t, file)
		req := historyReadRequest{Conv: historyCaptureConversation(t, capture), Limit: 16}
		for name, retarget := range map[string]func(*surface.Conversation){
			"channel":    func(c *surface.Conversation) { c.Channel = "foreign" },
			"no channel": func(c *surface.Conversation) { c.Channel = "" },
			"thread":     func(c *surface.Conversation) { c.Thread = "1000000099.000000" },
			"no thread":  func(c *surface.Conversation) { c.Thread = "" },
		} {
			if name == "no thread" && req.Conv.Thread == "" {
				continue
			}
			// Only the last message is retargeted: earlier valid messages must
			// not come back as a partial page.
			n := 0
			project := func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
				n++
				msg, include, err := historyIdentityProjection(conv, message)
				if n == len(historyRecordedMessages(t, capture)) {
					retarget(&msg.Ref.Conv)
				}
				return msg, include, err
			}
			page, err := projectHistoryPage(req, capture.Body, historyProjectionRawBound, project)
			if err == nil || page.Messages != nil || page.Next != "" {
				t.Fatalf("%s, foreign %s: page %+v, %v", file, name, page, err)
			}
		}
		// An omitted message is not checked: it is not part of the page.
		page, err := projectHistoryPage(req, capture.Body, historyProjectionRawBound, func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
			return surface.Inbound{Ref: surface.MessageRef{Conv: surface.Conversation{Channel: "foreign"}}}, false, nil
		})
		if err != nil || page.Messages != nil || page.Next == "" {
			t.Fatalf("%s: omitted foreign message: page %+v, %v", file, page, err)
		}
	}
}

func TestProjectHistoryPageKeepsContinuationWhenAllOmitted(t *testing.T) {
	omit := func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
		return surface.Inbound{}, false, nil
	}
	for file, next := range map[string]string{
		"bot-2026-11-28/00030-replies-1.json":            "opaque-20",
		"formats-2026-11-28/00035-format-history-1.json": "opaque-21",
		"formats-2026-11-28/00036-format-history-2.json": "opaque-23",
		"formats-2026-11-28/00037-format-history-3.json": "",
	} {
		capture := loadHistoryWireCapture(t, file)
		req := historyReadRequest{Conv: historyCaptureConversation(t, capture), Limit: 16}
		page, err := projectHistoryPage(req, capture.Body, historyProjectionRawBound, omit)
		if err != nil || len(page.Messages) != 0 || page.Next != next {
			t.Fatalf("%s: page %+v, %v; want next %q", file, page, err, next)
		}
	}

	// In-memory: an opaque cursor comes back byte for byte.
	const opaque = " bmV4dF90czox+/=é\\\"\t "
	body := historyWireMutation(t, "bot-2026-11-28/00032-history-1.json", func(fields map[string]json.RawMessage) {
		fields["response_metadata"], _ = json.Marshal(map[string]string{"next_cursor": opaque})
	})
	req := historyReadRequest{Conv: surface.Conversation{Channel: "C0000000004"}, Limit: 16}
	page, err := projectHistoryPage(req, body, historyProjectionRawBound, omit)
	if err != nil || page.Messages != nil || page.Next != opaque {
		t.Fatalf("opaque cursor: page %+v, %v", page, err)
	}

	// Filtering a whole page away continues the chain rather than ending it.
	files := historyWireChains["formats history"]
	conv := historyCaptureConversation(t, loadHistoryWireCapture(t, files[0]))
	calls := 0
	project := func(i int) historyMessageProjector {
		if i == 0 {
			return omit
		}
		return historyIdentityProjection
	}
	got, err := readHistory(context.Background(), conv, "", 8, 16, historyCaptureReader(t, files, &calls, project, nil))
	var stamps []string
	for _, msg := range got.Messages {
		stamps = append(stamps, msg.Cursor)
	}
	want := []string{"1000000005.248549", "1000000006.627819", "1000000008.000409"}
	if err != nil || !got.Complete || calls != len(files) || !slices.Equal(stamps, want) {
		t.Fatalf("history %q, %v, complete %v; calls %d", stamps, err, got.Complete, calls)
	}
}

func TestProjectHistoryPageOmitsAndRefuses(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00034-format-replies-2.json")
	req := historyReadRequest{Conv: historyCaptureConversation(t, capture), Limit: 16}

	// Omission keeps the remaining messages in service order.
	page, err := projectHistoryPage(req, capture.Body, historyProjectionRawBound, func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
		msg, _, err := historyIdentityProjection(conv, message)
		return msg, msg.Cursor != conv.Thread, err
	})
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Cursor != "1000000013.552179" || page.Next != "" {
		t.Fatalf("omitted root: page %+v, %v", page, err)
	}

	// A projector error after an included message returns nothing.
	n := 0
	page, err = projectHistoryPage(req, capture.Body, historyProjectionRawBound, func(conv surface.Conversation, message json.RawMessage) (surface.Inbound, bool, error) {
		if n++; n == 2 {
			return surface.Inbound{}, true, errors.New("projector refused")
		}
		return historyIdentityProjection(conv, message)
	})
	if err == nil || !strings.Contains(err.Error(), "projector refused") || page.Messages != nil || page.Next != "" {
		t.Fatalf("projector error: page %+v, %v", page, err)
	}

	// Malformed or failed pages and invalid arguments never reach the projector.
	never := func(surface.Conversation, json.RawMessage) (surface.Inbound, bool, error) {
		t.Fatal("projector called")
		return surface.Inbound{}, false, nil
	}
	for name, body := range map[string][]byte{
		"captured channel_not_found": loadHistoryWireCapture(t, "bot-2026-11-28/00035-no-bot-history.json").Body,
		"in-memory: truncated":       capture.Body[:len(capture.Body)/2],
		"in-memory: limited":         historyWireMutation(t, "bot-2026-11-28/00032-history-1.json", func(f map[string]json.RawMessage) { f["is_limited"] = json.RawMessage(`true`) }),
	} {
		if page, err := projectHistoryPage(req, body, historyProjectionRawBound, never); err == nil || page.Messages != nil || page.Next != "" {
			t.Fatalf("%s: page %+v, %v", name, page, err)
		}
	}
	if _, err := projectHistoryPage(historyReadRequest{Limit: 16}, capture.Body, historyProjectionRawBound, never); err == nil {
		t.Fatal("request without a conversation accepted")
	}
	if _, err := projectHistoryPage(req, capture.Body, historyProjectionRawBound, nil); err == nil {
		t.Fatal("nil projector accepted")
	}
}
