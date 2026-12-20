package discord

import (
	"context"
	"encoding/json"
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
