package discord

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func TestConfinedPartsClassifyBeforeTheSplit(t *testing.T) {
	d := &Driver{}
	root := "https://forge.example/acme/project"
	for _, text := range []string{
		"https://outside.example/secret", "[title](https://outside.example/secret)",
		"![image](https://outside.example/secret)", "<https://outside.example/secret>",
		"# https://outside.example/secret", "outside.example", "mailto:secret@outside.example",
		root + "?secret", root + "#secret", root + "/other", "https://forge.example.evil/acme/project",
		"https://user@forge.example/acme/project", "https://forge.example:443/acme/project",
		root + "/issues/1?secret", strings.Repeat("x", 75) + "https://outside.example/secret",
		"```\nhttps://outside.example/secret\n```",
	} {
		parts, err := d.confinedParts(text, []string{root}, 80)
		if err != nil {
			t.Fatal(err)
		}
		var restored strings.Builder
		for _, part := range parts {
			in, ok := strings.CutPrefix(part, "```\n")
			in, end := strings.CutSuffix(in, "\n```")
			if !ok || !end || strings.Contains(in, "```") || length(part) > 80 {
				t.Fatalf("unsafe part of %q: %q", text, part)
			}
			restored.WriteString(strings.ReplaceAll(in, "\u200b", ""))
		}
		if restored.String() != text {
			t.Fatalf("lost text: %q != %q", restored.String(), text)
		}
	}
	for _, address := range []string{root, root + "/issues/1", root + "/pull/2", root + "/commit/abcdef0", root + "/runs/3"} {
		parts, err := d.confinedParts(address, []string{root}, maxText)
		if err != nil || len(parts) != 1 || parts[0] != address {
			t.Fatalf("allowed address %q: %q, %v", address, parts, err)
		}
	}
}

// A confined post and edit go through the formatter and ask for no previews,
// against real committed REST replies; the same text posted as ordinary output
// keeps today's split, in which a cut address starts the second message.
func TestConfinedPostAndEditThroughCapturedREST(t *testing.T) {
	r := newFakeREST(t)
	th := id(payload(t, "bot/rest-post-thread-1.json")["channel_id"])
	route := "POST /channels/" + th + "/messages"
	for i := 1; i <= 4; i++ {
		r.serve(t, route, "bot/rest-post-thread-"+strconv.Itoa(i)+".json")
	}
	d := testDriver(t, botID(t), r, nil)
	conv := surface.Conversation{Channel: "1", Thread: th}
	root := "https://forge.example/acme/project"
	// The outside address starts inside the first message and ends inside the second.
	text := root + "/pull/2 " + strings.Repeat("x", 1950) + " https://outside.example/" + strings.Repeat("q", 40)
	choices := []surface.Choice{{Label: "Approve", Token: "fixture-approve"}, {Label: "Refuse", Token: "fixture-refuse"}}
	m := surface.Message{Text: text, Choices: choices, Confined: &surface.ConfinedPost{Repositories: []string{root}}}
	ref, err := d.Post(context.Background(), conv, "confined", m)
	reqs := r.requests(route)
	if err != nil || len(reqs) != 3 || ref.ID != id(payload(t, "bot/rest-post-thread-3.json")["id"]) {
		t.Fatalf("confined post: %d requests, %+v, %v", len(reqs), ref, err)
	}
	var restored strings.Builder
	for i, req := range reqs {
		body, _ := content(t, req)
		part, _ := body["content"].(string)
		if flags, _ := body["flags"].(float64); int(flags)&messageFlagSuppressEmbeds == 0 {
			t.Fatalf("part %d asks for previews: %#v", i, body)
		}
		components, _ := body["components"].([]any)
		if (len(components) != 0) != (i == len(reqs)-1) {
			t.Fatalf("choices must appear only on the last part: %#v", body)
		}
		if i == 0 {
			if part != root+"/pull/2" {
				t.Fatalf("allowed address = %q", part)
			}
			restored.WriteString(part)
			continue
		}
		in, ok := strings.CutPrefix(part, "```\n")
		in, end := strings.CutSuffix(in, "\n```")
		if !ok || !end || strings.Contains(in, "```") {
			t.Fatalf("part %d is not one complete code block: %q", i, part)
		}
		restored.WriteString(in)
	}
	if restored.String() != text {
		t.Fatalf("lost text: %q", restored.String())
	}

	r.serve(t, route, "bot/rest-post-thread-4.json")
	r.serve(t, route, "bot/rest-post-thread-1.json")
	if _, err := d.Post(context.Background(), conv, "ordinary", surface.Message{Text: text}); err != nil {
		t.Fatal(err)
	}
	ordinary := r.requests(route)[3:]
	if len(ordinary) != 2 {
		t.Fatalf("ordinary post: %d requests", len(ordinary))
	}
	for _, req := range ordinary {
		if body, _ := content(t, req); body["flags"] != nil {
			t.Fatalf("ordinary post changed its flags: %#v", body)
		}
	}
	if body, _ := content(t, ordinary[1]); !strings.HasPrefix(body["content"].(string), "https://outside.example/") {
		t.Fatalf("the ordinary split changed: %#v", body)
	}

	edit := capture(t, "bot/rest-edit.json")
	editPath := edit["request"].(map[string]any)["path"].(string)
	parts := strings.Split(editPath, "/") // /channels/<thread>/messages/<id>
	to := surface.MessageRef{Conv: surface.Conversation{Channel: "1", Thread: parts[2]}, ID: parts[4]}
	r.serve(t, "PATCH "+editPath, "bot/rest-edit.json")
	r.serve(t, "PATCH "+editPath, "bot/rest-edit.json")
	m = surface.Message{Text: "merged " + root + "/pull/2", Confined: &surface.ConfinedPost{Repositories: []string{root}}}
	if err := d.Edit(context.Background(), to, m); err != nil {
		t.Fatal(err)
	}
	if err := d.Edit(context.Background(), to, surface.Message{Text: "merged " + root + "/pull/2"}); err != nil {
		t.Fatal(err)
	}
	edits := r.requests("PATCH " + editPath)
	body, _ := content(t, edits[0])
	if flags, _ := body["flags"].(float64); int(flags)&messageFlagSuppressEmbeds == 0 || body["content"] != "```\nmerged "+root+"/pull/2\n```" {
		t.Fatalf("confined edit: %#v", body)
	}
	if body, _ := content(t, edits[1]); body["flags"] != nil || body["content"] != "merged "+root+"/pull/2" {
		t.Fatalf("ordinary edit changed: %#v", body)
	}
}

// The daemon's own dashboard links in a confined post keep the form they have
// elsewhere: an HTTPS one stays a navigation button, a local one plain text
// after the confined parts.
func TestConfinedPostKeepsDashboardLinks(t *testing.T) {
	r := newFakeREST(t)
	th := id(payload(t, "bot/rest-post-thread-1.json")["channel_id"])
	route := "POST /channels/" + th + "/messages"
	for i := 1; i <= 3; i++ {
		r.serve(t, route, "bot/rest-post-thread-"+strconv.Itoa(i)+".json")
	}
	d := testDriver(t, botID(t), r, nil)
	conv := surface.Conversation{Channel: "1", Thread: th}
	for _, dashboard := range []string{"https://dash.example.com/?thread=1", "http://localhost:1234/?thread=1"} {
		m := surface.Message{Text: "Now: Thinking", Links: []surface.Link{{Label: "Live terminal", URL: dashboard}}, Confined: &surface.ConfinedPost{}}
		if _, err := d.Post(context.Background(), conv, dashboard, m); err != nil {
			t.Fatal(err)
		}
	}
	reqs := r.requests(route)
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	var bodies []map[string]any
	for _, req := range reqs {
		body, _ := content(t, req)
		if flags, _ := body["flags"].(float64); int(flags)&messageFlagSuppressEmbeds == 0 {
			t.Fatalf("a confined part asks for previews: %#v", body)
		}
		bodies = append(bodies, body)
	}
	button, _ := json.Marshal(bodies[0]["components"])
	if bodies[0]["content"] != "```\nNow: Thinking\n```" || !strings.Contains(string(button), `"url":"https://dash.example.com/?thread=1"`) {
		t.Fatalf("HTTPS dashboard link: %#v", bodies[0])
	}
	if bodies[1]["content"] != "```\nNow: Thinking\n```" || bodies[2]["content"] != "Live terminal: <http://localhost:1234/?thread=1>" {
		t.Fatalf("local dashboard link: %#v, %#v", bodies[1], bodies[2])
	}
}

// A confined answer to a command takes the same parts as a confined post, with
// no previews on the replaced deferred response and on every follow-up; the
// same text answered as ordinary output keeps today's split and no flags.
func TestConfinedCommandAnswerAsksForNoPreviews(t *testing.T) {
	root := "https://forge.example/acme/project"
	text := root + "/pull/2 " + strings.Repeat("x", 1950) + " https://outside.example/" + strings.Repeat("q", 40)
	choices := []surface.Choice{{Label: "Approve", Token: "fixture-approve"}, {Label: "Refuse", Token: "fixture-refuse"}}
	const person = "123456789012345678"
	answer := func(confined *surface.ConfinedPost) (*Driver, []map[string]any) {
		r := newFakeREST(t)
		d := testDriver(t, botID(t), r, nil)
		in, c := command(t, d, r, "commands/gw-01-INTERACTION_CREATE.json", "commands/rest-command-ack-channel.json")
		follow := "POST /webhooks/" + id(in["application_id"]) + "/" + in["token"].(string)
		m := surface.Message{Text: text, Notify: []string{person}, Choices: choices, ReplyTo: c.Reply, Quiet: true, Confined: confined}
		want := 2 // the ordinary split
		if confined != nil {
			parts, err := d.confinedMessages(m)
			if err != nil || len(parts) < 2 {
				t.Fatalf("the text needs at least two confined parts: %d, %v", len(parts), err)
			}
			want = len(parts)
		}
		r.serve(t, "PATCH "+answerKey(in), "commands/rest-command-answer-channel.json")
		for i := 1; i < want; i++ {
			r.serve(t, follow, "commands/rest-command-answer-channel.json")
		}
		if _, err := d.Post(context.Background(), c.Conv, "k", m); err != nil {
			t.Fatal(err)
		}
		if n := r.called("PATCH " + answerKey(in)); n != 1 {
			t.Fatalf("the deferred response was replaced %d times", n)
		}
		bodies := []map[string]any{}
		first, _ := content(t, r.requests("PATCH " + answerKey(in))[0])
		bodies = append(bodies, first)
		for _, req := range r.requests(follow) {
			body, _ := content(t, req)
			bodies = append(bodies, body)
		}
		if len(bodies) != want {
			t.Fatalf("%d messages, want %d", len(bodies), want)
		}
		return d, bodies
	}

	confined := &surface.ConfinedPost{Repositories: []string{root}}
	d, bodies := answer(confined)
	parts, err := d.confinedMessages(surface.Message{Text: text, Notify: []string{person}, Confined: confined})
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		// A quiet answer's follow-ups also send no notification; the response
		// replaced by the first part has no such flag.
		wantFlags := float64(messageFlagSuppressEmbeds)
		if i > 0 {
			wantFlags += messageFlagSuppressNotifications
		}
		if body["flags"] != wantFlags {
			t.Fatalf("message %d of the answer has flags %v, want %v: %#v", i, body["flags"], wantFlags, body)
		}
		if body["content"] != parts[i] || length(parts[i]) > maxText {
			t.Fatalf("message %d is not confined part %d: %#v", i, i, body["content"])
		}
		mentions, _ := body["allowed_mentions"].(map[string]any)
		users, _ := mentions["users"].([]any)
		if (len(users) != 0) != (i == 0) {
			t.Fatalf("the pings belong to the first message only: %d: %#v", i, mentions)
		}
		if components, _ := body["components"].([]any); (len(components) != 0) != (i == len(bodies)-1) {
			t.Fatalf("choices must appear only on the last message: %d: %#v", i, body)
		}
	}
	if !strings.HasPrefix(parts[0], "<@"+person+"> "+root+"/pull/2") {
		t.Fatalf("the ping or the allowed address is missing: %q", parts[0])
	}

	_, ordinary := answer(nil)
	for i, body := range ordinary {
		if want := []any{nil, float64(messageFlagSuppressNotifications)}[min(i, 1)]; body["flags"] != want {
			t.Fatalf("ordinary answer %d changed its flags: %#v", i, body)
		}
	}
	if want := split("<@"+person+"> "+text, maxText); ordinary[0]["content"] != want[0] || ordinary[1]["content"] != want[1] {
		t.Fatalf("the ordinary split changed: %#v", ordinary)
	}
}

// Navigation that cannot fit in a message of its own is refused for a
// confined post, not retried: the report-attachment overflow is not used, so
// no text goes into a file.
func TestConfinedPostRefusesNavigationOverflow(t *testing.T) {
	r := newFakeREST(t)
	th := id(payload(t, "bot/rest-post-thread-1.json")["channel_id"])
	d := testDriver(t, botID(t), r, nil)
	conv := surface.Conversation{Channel: "1", Thread: th}
	local := "http://localhost:1234/?thread=" + strings.Repeat("1", maxText)
	m := surface.Message{Text: "Now: Thinking", Links: []surface.Link{{Label: "Live terminal", URL: local}}, Confined: &surface.ConfinedPost{}}
	_, err := d.Post(context.Background(), conv, "overflow", m)
	if !errors.Is(err, surface.ErrRefused) {
		t.Fatalf("a navigation overflow is %v, want a refusal", err)
	}
	if n := r.called("POST /channels/" + th + "/messages"); n != 0 {
		t.Fatalf("%d requests were sent", n)
	}
}
