package discord

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

// The owner's Japanese login alert, composed from the real catalog the way
// the chat front end composes it, crosses the captured direct-message request
// shape unchanged: the driver neither translates nor alters its content or
// its New link button.
func TestLoginJapaneseCapturedRequestShape(t *testing.T) {
	catalog, err := textcatalog.Load(os.DirFS("../../chat/textcatalog/data"))
	if err != nil {
		t.Fatal(err)
	}
	render := func(lang, id string, values map[string]string) string {
		t.Helper()
		s, err := catalog.Render(id, lang, values)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// listed is how many stopped threads the front end names before it
	// only counts the rest (maxListed in the chat package).
	const listed = 15
	// compose builds the alert in the order the front end's composer does:
	// who is logged out, the stopped threads, then the state's lines.
	compose := func(threads []string, state ...string) string {
		var b strings.Builder
		b.WriteString(render("ja", "login.outage.logged_out", map[string]string{"agent": "claude", "instance": "本番"}) + "\n")
		b.WriteString(render("ja", "login.outage.stopped_threads", map[string]string{"count": strconv.Itoa(len(threads))}) + "\n")
		for i, name := range threads {
			if i == listed {
				b.WriteString(render("ja", "login.outage.more_threads", map[string]string{"count": strconv.Itoa(len(threads) - listed)}) + "\n")
				break
			}
			b.WriteString("- " + name + "\n")
		}
		for _, line := range state {
			b.WriteString(line + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	threads := []string{"#41 ログイン切れの調査", "#42"}
	// The sign-in link an agent printed, from its captured login output.
	out, err := os.ReadFile("../../agent/claudecode/testdata/2.1.322/login/stdout.txt")
	if err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`https://\S+`).FindString(string(out))
	if link == "" {
		t.Fatal("no sign-in link in the captured login output")
	}
	signIn := []string{
		render("ja", "login.outage.sign_in", map[string]string{"link": link}),
		render("ja", "login.outage.show_code", map[string]string{"code": "ABCD-EFGH"}),
		render("ja", "login.outage.send_code_until", map[string]string{"time": "12:34 UTC"}),
	}
	// Many stopped threads with the longest titles: core cuts a title to
	// 80 bytes, and 80 one-byte characters are the most UTF-16 code units.
	many := make([]string, 40)
	for i := range many {
		many[i] = fmt.Sprintf("#%d %s", 100000+i, strings.Repeat("x", 80))
	}
	// newLink is the choice the front end offers; wantLabel is what the
	// request must carry.
	newLink := render("ja", "login.button.new_link", nil)
	wantLabel := render("ja", "login.button.new_link", nil)
	token := "login:claude#7"

	cases := []struct {
		name    string
		text    string
		buttons bool
	}{
		{"link", compose(threads, signIn...), true},
		{"expired", compose(threads, render("ja", "login.outage.expired", nil)), true},
		{"failed", compose(threads, render("ja", "login.outage.failed", map[string]string{"detail": "認証サーバーが応答しません"})), true},
		{"start", compose(threads, render("ja", "login.outage.start", nil)), true},
		{"restored", compose(threads, render("ja", "login.outage.logged_in", nil)), false},
		{"no-relay", compose(threads, render("ja", "login.outage.no_relay", nil)), false},
		{"many threads", compose(many, signIn...), true},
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
	// The captured direct-message button: the shape a choice must keep.
	captured := capture(t, "person/rest-post-button.json")["request"].(map[string]any)["body"].(map[string]any)
	shape := captured["components"].([]any)[0].(map[string]any)["components"].([]any)[0].(map[string]any)

	check := func(name, op string, body map[string]any, text string, buttons bool) {
		t.Helper()
		if body["content"] != text {
			t.Fatalf("%s %s: content: the driver changed the composed Japanese text:\n got %q\nwant %q", name, op, body["content"], text)
		}
		if n := length(text); n > maxText {
			t.Fatalf("%s %s: content limit: %d UTF-16 code units, at most %d fit", name, op, n, maxText)
		}
		rows, _ := body["components"].([]any)
		if !buttons {
			if len(rows) != 0 {
				t.Fatalf("%s %s: components: a message without a choice carries %v", name, op, rows)
			}
			return
		}
		if len(rows) != 1 {
			t.Fatalf("%s %s: components: want one row, got %v", name, op, body["components"])
		}
		row := rows[0].(map[string]any)["components"].([]any)
		if len(row) != 1 {
			t.Fatalf("%s %s: components: want one button, got %v", name, op, row)
		}
		button := row[0].(map[string]any)
		label, _ := button["label"].(string)
		if label != wantLabel {
			t.Fatalf("%s %s: button label: got %q, want the Japanese %q", name, op, label, wantLabel)
		}
		if utf8.RuneCountInString(label) > maxButtonLabel || length(label) > 80 {
			t.Fatalf("%s %s: button label limit: %q", name, op, label)
		}
		if button["custom_id"] != token || len(token) > 100 {
			t.Fatalf("%s %s: button custom_id: got %v, want %q", name, op, button["custom_id"], token)
		}
		if button["type"] != shape["type"] || button["style"] != shape["style"] {
			t.Fatalf("%s %s: button shape: got type %v style %v, captured type %v style %v", name, op, button["type"], button["style"], shape["type"], shape["style"])
		}
	}

	for i, c := range cases {
		m := surface.Message{Text: c.text}
		if c.buttons {
			m.Choices = []surface.Choice{{Label: newLink, Token: token}}
		}
		before := len(r.requests(postKey))
		ref, err := d.Post(context.Background(), conv, "login."+strconv.Itoa(i), m)
		if err != nil {
			t.Fatalf("%s: post: %v", c.name, err)
		}
		posts := r.requests(postKey)
		if len(posts) != before+1 {
			t.Fatalf("%s: content limit: the alert took %d requests, want one", c.name, len(posts)-before)
		}
		body, files := content(t, posts[len(posts)-1])
		if len(files) != 0 {
			t.Fatalf("%s: post carried files %v", c.name, files)
		}
		check(c.name, "post", body, c.text, c.buttons)

		before = len(r.requests(editKey))
		if err := d.Edit(context.Background(), ref, m); err != nil {
			t.Fatalf("%s: edit: %v", c.name, err)
		}
		edits := r.requests(editKey)
		if len(edits) != before+1 {
			t.Fatalf("%s: edit: %d requests, want one", c.name, len(edits)-before)
		}
		body, files = content(t, edits[len(edits)-1])
		if len(files) != 0 {
			t.Fatalf("%s: edit carried files %v", c.name, files)
		}
		check(c.name, "edit", body, c.text, c.buttons)
	}
	// The long alert names only the first threads and counts the rest. This
	// checks the test's own compose: the front end's composer is not
	// reachable from this package.
	long := cases[len(cases)-1].text
	if !strings.Contains(long, render("ja", "login.outage.more_threads", map[string]string{"count": "25"})) || strings.Contains(long, "#100015 ") || !strings.Contains(long, link) {
		t.Fatalf("many threads: listing: %q", long)
	}
	// The labels checked are the Japanese ones, not the English catalog's.
	if wantLabel == render("en", "login.button.new_link", nil) {
		t.Fatal("button label: the Japanese and English labels are the same")
	}
}
