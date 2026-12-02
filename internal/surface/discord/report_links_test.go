package discord

import (
	"context"
	"github.com/yousan/hataori/internal/surface"
	"strconv"
	"strings"
	"testing"
)

// Replay the real DM creation, message creation and edit envelopes. The
// response decoder still consumes only message identity; assert the newly
// generated outgoing component and text bodies independently.
func TestReportLinkBoundaryCapturedResponses(t *testing.T) {
	for _, size := range []int{512, 513} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			r := newFakeREST(t)
			r.serve(t, "POST /users/@me/channels", "person/rest-open-direct.json")
			dm := payload(t, "person/rest-open-direct.json")
			posted := payload(t, "person/rest-post-button.json")
			owner := id(capture(t, "person/rest-open-direct.json")["request"].(map[string]any)["body"].(map[string]any)["recipient_id"])
			postKey := "POST /channels/" + id(dm["id"]) + "/messages"
			editKey := "PATCH /channels/" + id(dm["id"]) + "/messages/" + id(posted["id"])
			r.serve(t, postKey, "person/rest-post-button.json")
			r.serve(t, editKey, "person/rest-edit-direct.json")
			d := testDriver(t, botID(t), r, nil)
			ctx := context.Background()
			conv, err := d.OpenDirect(ctx, owner)
			if err != nil {
				t.Fatal(err)
			}
			prefix := "https://github.com/yousan/hataori/issues/new?body="
			link := prefix + strings.Repeat("a", size-len(prefix))
			m := surface.Message{Text: "Complete scrubbed draft", Links: []surface.Link{{Label: "Review issue draft", URL: link}}}
			ref, err := d.Post(ctx, conv, "report.1", m)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.Edit(ctx, ref, m); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{postKey, editKey} {
				reqs := r.requests(key)
				if len(reqs) != 1 {
					t.Fatalf("%s: %d requests", key, len(reqs))
				}
				b, _ := content(t, reqs[0])
				rows, _ := b["components"].([]any)
				if size == 512 {
					if b["content"] != m.Text || len(rows) != 1 {
						t.Fatalf("button rendering: %v", b)
					}
					button := rows[0].(map[string]any)["components"].([]any)[0].(map[string]any)
					if button["style"] != 5.0 || button["type"] != 2.0 || button["url"] != link || button["custom_id"] != nil {
						t.Fatalf("button: %v", button)
					}
				} else {
					if len(rows) != 0 || b["content"] != m.Text+"\nReview issue draft: <"+link+">" {
						t.Fatalf("text rendering: %v", b)
					}
				}
			}
		})
	}
}

func TestReportLinkTooLongRefusesWithoutSplitting(t *testing.T) {
	r := newFakeREST(t)
	d := testDriver(t, botID(t), r, nil)
	m := surface.Message{Text: "Complete draft", Links: []surface.Link{{Label: "Review", URL: "https://example.invalid/" + strings.Repeat("a", 2000)}}}
	_, err := d.Post(context.Background(), surface.Conversation{Channel: botID(t).String()}, "report.1", m)
	if err == nil || !strings.Contains(err.Error(), "2000-character") || !strings.Contains(err.Error(), "hataori report") {
		t.Fatalf("missing limit/alternative: %v", err)
	}
	if err := d.Edit(context.Background(), surface.MessageRef{Conv: surface.Conversation{Channel: botID(t).String()}, ID: botID(t).String()}, m); err == nil {
		t.Fatal("edit accepted oversized report")
	}
}
