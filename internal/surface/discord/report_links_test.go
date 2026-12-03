package discord

import (
	"context"
	"github.com/yousan/hataori/internal/surface"
	"io"
	"mime"
	"mime/multipart"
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
			m := surface.Message{Text: "Complete scrubbed draft", Choices: []surface.Choice{{Label: "Request agent summary", Token: "report-summary:1:1"}}, Links: []surface.Link{{Label: "Review issue draft", URL: link}}}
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
					if b["content"] != m.Text || len(rows) != 2 {
						t.Fatalf("button rendering: %v", b)
					}
					button := rows[1].(map[string]any)["components"].([]any)[0].(map[string]any)
					if button["style"] != 5.0 || button["type"] != 2.0 || button["url"] != link || button["custom_id"] != nil {
						t.Fatalf("button: %v", button)
					}
				} else {
					if len(rows) != 1 || b["content"] != m.Text+"\nReview issue draft: <"+link+">" {
						t.Fatalf("text rendering: %v", b)
					}
				}
			}
		})
	}
}

func TestReportLinkTooLongProvidesLosslessAttachment(t *testing.T) {
	r := newFakeREST(t)
	dm := payload(t, "person/rest-open-direct.json")
	posted := payload(t, "person/rest-post-button.json")
	conv := surface.Conversation{Channel: id(dm["id"])}
	postKey := "POST /channels/" + conv.Channel + "/messages"
	editKey := "PATCH /channels/" + conv.Channel + "/messages/" + id(posted["id"])
	r.serve(t, postKey, "person/rest-post-button.json")
	r.serve(t, editKey, "person/rest-edit-direct.json")
	d := testDriver(t, botID(t), r, nil)
	link := "https://example.invalid/" + strings.Repeat("a", 2000)
	m := surface.Message{Text: "Complete scrubbed summary draft", Links: []surface.Link{{Label: "Review", URL: link}}, Choices: []surface.Choice{{Label: "Request agent summary", Token: "report-summary:1:1"}}}
	ref, err := d.Post(context.Background(), conv, "report.1", m)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{postKey, editKey} {
		reqs := r.requests(key)
		if len(reqs) != 1 {
			t.Fatalf("requests: %d", len(reqs))
		}
		b, names := content(t, reqs[0])
		text, _ := b["content"].(string)
		if !strings.Contains(text, "2000 UTF-16 code-unit") || !strings.Contains(text, "Download report-draft.txt") || length(text) > 2000 || len(names) != 1 || names[0] != "report-draft.txt" {
			t.Fatalf("fallback: %v %v", b, names)
		}
		if len(b["components"].([]any)) != 1 {
			t.Fatal("lost explicit summary choice")
		}
		_, params, _ := mime.ParseMediaType(reqs[0].contentType)
		mr := multipart.NewReader(strings.NewReader(string(reqs[0].body)), params["boundary"])
		found := false
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			if p.FileName() == "report-draft.txt" {
				raw, _ := io.ReadAll(p)
				if string(raw) != m.Text+"\nReview: <"+link+">" {
					t.Fatal("attachment lost content")
				}
				found = true
			}
		}
		if !found {
			t.Fatal("missing complete draft")
		}
	}
	// An inline replacement must remove a formerly downloadable version.
	m.Links[0].URL = "https://example.invalid/new"
	if err := d.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	reqs := r.requests(editKey)
	b, _ := content(t, reqs[len(reqs)-1])
	attachments, ok := b["attachments"].([]any)
	if !ok || len(attachments) != 0 {
		t.Fatalf("stale attachment retained: %v", b)
	}

}
