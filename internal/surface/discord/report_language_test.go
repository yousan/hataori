package discord

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
	"os"
)

// Finished Japanese text crosses the same captured request shape as English.
// The driver neither chooses a language nor translates any label or payload.
func TestReportJapaneseCapturedRequestShape(t *testing.T) {
	catalog, err := textcatalog.Load(os.DirFS("../../chat/textcatalog/data"))
	if err != nil {
		t.Fatal(err)
	}
	render := func(id string, values map[string]string) string {
		t.Helper()
		s, err := catalog.Render(id, "ja", values)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	r := newFakeREST(t)
	dm := payload(t, "person/rest-open-direct.json")
	posted := payload(t, "person/rest-post-button.json")
	conv := surface.Conversation{Channel: id(dm["id"])}
	postKey := "POST /channels/" + conv.Channel + "/messages"
	editKey := "PATCH /channels/" + conv.Channel + "/messages/" + id(posted["id"])
	r.serve(t, postKey, "person/rest-post-button.json")
	r.serve(t, editKey, "person/rest-edit-direct.json")
	d := testDriver(t, botID(t), r, nil)
	captured := capture(t, "choices/rest-post-buttons.json")["request"].(map[string]any)["body"].(map[string]any)
	shape := captured["components"].([]any)[0].(map[string]any)["components"].([]any)[0].(map[string]any)
	choices := []surface.Choice{}
	for _, c := range []struct{ id, action string }{{"tracker.send_once", "once"}, {"tracker.send_always", "always"}, {"tracker.send_no", "no"}} {
		choices = append(choices, surface.Choice{Label: render(c.id, nil), Token: "report-send:" + c.action + ":1:fixture:1"})
	}
	notice := render("tracker.destination", map[string]string{"host": "tracker.invalid"})
	m := surface.Message{Text: notice + render("tracker.available", map[string]string{"count": "2", "thread": "#42"}) + render("tracker.first_failure", map[string]string{"draft": "- 操作: start\n- 失敗理由:\n\ncrashed"}), Choices: choices, AttachmentNotice: notice}
	ref, err := d.Post(context.Background(), conv, "report.1", m)
	if err != nil {
		t.Fatal(err)
	}
	check := func(body map[string]any, choices []surface.Choice) {
		t.Helper()
		row := body["components"].([]any)[0].(map[string]any)["components"].([]any)
		if len(row) != len(choices) {
			t.Fatal("lost choices")
		}
		for i, c := range choices {
			button := row[i].(map[string]any)
			if button["label"] != c.Label || button["custom_id"] != c.Token || button["type"] != shape["type"] || button["style"] != float64(1) || utf8.RuneCountInString(c.Label) > maxButtonLabel || length(c.Label) > 80 || len(c.Token) > 100 {
				t.Fatalf("captured button shape/limits: %v", button)
			}
		}
	}
	body, _ := content(t, r.requests(postKey)[0])
	check(body, choices)
	if body["content"] != m.Text {
		t.Fatal("driver changed finished Japanese text")
	}
	// The large receipt retains the translated quota/destination/status and
	// download text verbatim, and never adds an English fallback suffix.
	m.Text = notice + "\n" + strings.Repeat("イベント全文。", 500)
	m.Choices = []surface.Choice{{Label: render("tracker.stop_automatic", nil), Token: "report-send:stop:1:fixture:1"}}
	m.AttachmentNotice = notice + "\n" + render("tracker.status.sent_automatically", map[string]string{"host": "tracker.invalid"})
	m.AttachmentText = m.AttachmentNotice + render("reportdisplay.download", nil)
	if err := d.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	body, names := content(t, r.requests(editKey)[0])
	check(body, m.Choices)
	if body["content"] != m.AttachmentText || len(names) != 1 || names[0] != "report-draft.txt" || length(m.AttachmentText) > 2000 {
		t.Fatalf("attachment: %v %v", body, names)
	}
	// Both plain-offer buttons also fit, including the issue navigation shape.
	m = surface.Message{Text: render("report.offer", map[string]string{"count": "1", "thread": "#42", "draft": "crashed"}), Links: []surface.Link{{Label: render("report.review_draft", nil), URL: "https://example.invalid/draft"}}, Choices: []surface.Choice{{Label: render("report.request_summary", nil), Token: "report-summary:1:1"}}}
	if err := d.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	body, _ = content(t, r.requests(editKey)[1])
	check(body, m.Choices)
	rows := body["components"].([]any)
	link := rows[1].(map[string]any)["components"].([]any)[0].(map[string]any)
	if link["label"] != m.Links[0].Label || link["url"] != m.Links[0].URL || link["style"] != float64(5) || length(m.Links[0].Label) > 80 {
		t.Fatalf("review link: %v", link)
	}
	// A plain oversized offer uses producer text too; links remain in the file.
	m.Text = strings.Repeat("失敗の下書き。", 500)
	m.AttachmentText = render("reportdisplay.attachment_review", nil) + render("reportdisplay.download", nil)
	if err := d.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	body, _ = content(t, r.requests(editKey)[2])
	if body["content"] != m.AttachmentText {
		t.Fatal("plain offer fallback not localized")
	}
}

// English producers supply finished attachment text too. It replaces the
// content only when the message overflows; a message that fits is unchanged.
func TestReportEnglishAttachmentTextOnlyOnOverflow(t *testing.T) {
	catalog, err := textcatalog.Load(os.DirFS("../../chat/textcatalog/data"))
	if err != nil {
		t.Fatal(err)
	}
	render := func(id string) string {
		t.Helper()
		s, err := catalog.Render(id, "en", nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	r := newFakeREST(t)
	dm := payload(t, "person/rest-open-direct.json")
	conv := surface.Conversation{Channel: id(dm["id"])}
	postKey := "POST /channels/" + conv.Channel + "/messages"
	r.serve(t, postKey, "person/rest-post-button.json")
	d := testDriver(t, botID(t), r, nil)
	reply := surface.Message{Text: "Requested agent summary for #42. Review before filing; nothing is submitted automatically.\n\n- Operation: start", Links: []surface.Link{{Label: "Review issue draft", URL: "https://example.invalid/draft"}}}
	withText := reply
	withText.AttachmentText = render("reportdisplay.attachment_review") + render("reportdisplay.download")
	for i, m := range []surface.Message{reply, withText} {
		if _, err := d.Post(context.Background(), conv, fmt.Sprintf("report.%d", i), m); err != nil {
			t.Fatal(err)
		}
	}
	short := r.requests(postKey)
	strip := func(b []byte) string {
		return regexp.MustCompile(`"nonce":"[0-9a-f]+"`).ReplaceAllString(string(b), "")
	}
	if short[0].contentType != short[1].contentType || strip(short[0].body) != strip(short[1].body) {
		t.Fatalf("attachment text changed a message that fits:\n%s\n%s", short[0].body, short[1].body)
	}
	// A summary reply has no summary choice, so its fallback offers none.
	withText.Text = strings.Repeat("Summary line.\n", 200)
	if _, err := d.Post(context.Background(), conv, "report.2", withText); err != nil {
		t.Fatal(err)
	}
	body, names := content(t, r.requests(postKey)[2])
	if body["content"] != withText.AttachmentText || len(names) != 1 || names[0] != "report-draft.txt" || strings.Contains(body["content"].(string), "summary") {
		t.Fatalf("summary reply fallback: %v %v", body, names)
	}
}
