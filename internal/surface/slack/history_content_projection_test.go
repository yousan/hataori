package slack

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Workspace, author and admission are normalized fixture inputs, never facts
// inferred from team, user, bot_id or webhook fields in the recorded objects.
// Accepting supported content here grants no real bot or webhook authority.
const historyContentWorkspace = "normalized-fixture-workspace"

func historyContentProjection(conv surface.Conversation, raw json.RawMessage) (surface.Inbound, bool, error) {
	facts, err := decodeMessageContentWire(messageAddressWireInput{Workspace: historyContentWorkspace, Channel: conv.Channel}, raw)
	if err != nil {
		return surface.Inbound{}, false, err
	}
	address := facts.Address
	observed := surface.Conversation{Channel: address.Channel}
	if address.Root != nil {
		observed.Thread = address.Root.ID
	}
	if conv.Thread != "" && address.Root == nil {
		// Replies pages repeat their parent. Omit it explicitly; assigning
		// the requested root to its conversation would fabricate a reply.
		if address.ID != conv.Thread {
			return surface.Inbound{}, false, errors.New("fixture projector: unexpected parent")
		}
		return surface.Inbound{}, false, nil
	}
	return surface.Inbound{
		Ref:    surface.MessageRef{Conv: observed, ID: address.ID},
		Cursor: address.ID,
		Text:   facts.Text,
		Author: surface.Author{Kind: surface.Person, ID: "normalized-fixture-author", Name: "fixture"},
	}, true, nil
}

func TestHistoryContentProjectionCapturedPages(t *testing.T) {
	for name, files := range historyWireChains {
		for _, file := range files {
			t.Run(name+"/"+file, func(t *testing.T) {
				capture := loadHistoryWireCapture(t, file)
				conv := historyCaptureConversation(t, capture)
				var recorded struct {
					Messages []struct {
						TS, Text string
						ThreadTS string `json:"thread_ts"`
					}
					Metadata struct {
						Next string `json:"next_cursor"`
					} `json:"response_metadata"`
				}
				if err := json.Unmarshal(capture.Body, &recorded); err != nil {
					t.Fatal(err)
				}
				var want []surface.Inbound
				for _, msg := range recorded.Messages {
					if conv.Thread != "" && msg.TS == conv.Thread {
						if msg.ThreadTS != msg.TS {
							t.Fatal("capture no longer contains a self-rooted parent")
						}
						continue
					}
					// These unchanged page captures have plain fallback text.
					// Expected values do not call the production decoder.
					want = append(want, surface.Inbound{
						Ref: surface.MessageRef{Conv: conv, ID: msg.TS}, Cursor: msg.TS, Text: msg.Text,
						Author: surface.Author{Kind: surface.Person, ID: "normalized-fixture-author", Name: "fixture"},
					})
				}
				page, err := projectHistoryPage(historyReadRequest{Conv: conv}, capture.Body, historyProjectionRawBound, historyContentProjection)
				if err != nil || !reflect.DeepEqual(page.Messages, want) || page.Next != recorded.Metadata.Next {
					t.Fatalf("page = %+v, %v; want messages %+v, next %q", page, err, want, recorded.Metadata.Next)
				}
			})
		}
	}
}

func TestHistoryContentProjectionCapturedParentRemainsParent(t *testing.T) {
	for _, file := range []string{"bot-2026-11-28/00030-replies-1.json", "formats-2026-11-28/00033-format-replies-1.json"} {
		t.Run(file, func(t *testing.T) {
			capture := loadHistoryWireCapture(t, file)
			thread := historyCaptureConversation(t, capture)
			parent := historyRecordedMessages(t, capture)[0]
			facts, err := decodeMessageContentWire(messageAddressWireInput{Workspace: historyContentWorkspace, Channel: thread.Channel}, parent)
			if err != nil || facts.Address.ID != thread.Thread || facts.Address.Root != nil || facts.Address.Kind != inboundChannelPost {
				t.Fatalf("parent content = %+v, %v", facts, err)
			}
			msg, include, err := historyContentProjection(surface.Conversation{Channel: thread.Channel}, parent)
			if err != nil || !include || msg.Ref.ID != thread.Thread || msg.Ref.Conv.Thread != "" {
				t.Fatalf("channel parent = %+v, %v, %v", msg, include, err)
			}
			_, include, err = historyContentProjection(thread, parent)
			if err != nil || include {
				t.Fatalf("replies parent included = %v, %v", include, err)
			}
		})
	}
}

func TestHistoryContentProjectionAllOmittedKeepsContinuation(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	conv := historyCaptureConversation(t, capture)
	calls := 0
	page, err := projectHistoryPage(historyReadRequest{Conv: conv}, capture.Body, historyProjectionRawBound,
		func(conv surface.Conversation, raw json.RawMessage) (surface.Inbound, bool, error) {
			calls++
			_, _, err := historyContentProjection(conv, raw)
			// Normalized fixture admission omits every successfully decoded record.
			return surface.Inbound{}, false, err
		})
	if err != nil || len(page.Messages) != 0 || page.Next != "opaque-17" || calls != 3 {
		t.Fatalf("omitted page = %+v, %v; content calls = %d", page, err, calls)
	}
}

func TestHistoryContentProjectionRawBoundBeforeContent(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	calls := 0
	page, err := projectHistoryPage(historyReadRequest{Conv: historyCaptureConversation(t, capture)}, capture.Body, 2,
		func(conv surface.Conversation, raw json.RawMessage) (surface.Inbound, bool, error) {
			calls++
			_, _, err := historyContentProjection(conv, raw)
			return surface.Inbound{}, false, err
		})
	if err == nil || calls != 0 || !reflect.DeepEqual(page, historyReadPage{}) {
		t.Fatalf("oversized page = %+v, %v; content calls = %d", page, err, calls)
	}
}

// In-memory synthetic variants of supported captured messages; these are not
// new service evidence. The first record succeeds before the second fails.
func TestHistoryContentProjectionSyntheticConflictHasNoPartialPage(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	conv := historyCaptureConversation(t, capture)
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   error
	}{
		{"channel conflict", func(m map[string]any) { m["channel"] = "synthetic-other-channel" }, errMessageAddressInput},
		{"root conflict", func(m map[string]any) { m["thread_ts"] = "1000000001.000000" }, nil},
		{"malformed text", func(m map[string]any) { m["text"] = nil }, errMessageContentMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := historyRecordedMessages(t, capture)
			// Start with an accepted reply, so discarding partial work is observable.
			body := historyContentSyntheticPage(t, capture.Body, []json.RawMessage{raw[1], messageAddressMutate(t, raw[2], tc.change)})
			calls, accepted := 0, 0
			page, err := projectHistoryPage(historyReadRequest{Conv: conv}, body, historyProjectionRawBound,
				func(conv surface.Conversation, raw json.RawMessage) (surface.Inbound, bool, error) {
					calls++
					msg, include, err := historyContentProjection(conv, raw)
					if err == nil && include && msg.Ref.Conv == conv {
						accepted++
					}
					return msg, include, err
				})
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || calls != 2 || accepted != 1 || !reflect.DeepEqual(page, historyReadPage{}) {
				t.Fatalf("conflicting page = %+v, %v; calls = %d, accepted = %d", page, err, calls, accepted)
			}
		})
	}
}

func TestHistoryContentProjectionSyntheticTextDecodedOnce(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	conv := historyCaptureConversation(t, capture)
	raw := historyRecordedMessages(t, capture)
	// Synthetic text stresses decoding; timestamp strings stay captured verbatim.
	raw[1] = messageAddressMutate(t, raw[1], func(m map[string]any) {
		m["text"] = "&amp;lt; &lt;@U0000000023&gt; <https://example.invalid/a>"
	})
	page, err := projectHistoryPage(historyReadRequest{Conv: conv}, historyContentSyntheticPage(t, capture.Body, raw), historyProjectionRawBound, historyContentProjection)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("synthetic page = %+v, %v", page, err)
	}
	msg := page.Messages[0]
	if msg.Text != "&lt; <@U0000000023> https://example.invalid/a" || msg.Ref.ID != "1000000009.370349" || msg.Cursor != msg.Ref.ID || msg.Ref.Conv != conv {
		t.Fatalf("decoded reply = %+v", msg)
	}
}

func historyContentSyntheticPage(t *testing.T, body []byte, messages []json.RawMessage) []byte {
	t.Helper()
	var page map[string]json.RawMessage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	page["messages"] = raw
	result, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
