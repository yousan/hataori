package discord

import (
	"context"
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

// This exercises prepared parts through the existing driver against real
// committed REST replies. It does not claim delivery-policy wiring or preview
// suppression: those remain held until the status-card boundary is released.
func TestPreparedConfinedPartsThroughCapturedREST(t *testing.T) {
	r := newFakeREST(t)
	th := id(payload(t, "bot/rest-post-thread-1.json")["channel_id"])
	route := "POST /channels/" + th + "/messages"
	r.serve(t, route, "bot/rest-post-thread-1.json")
	r.serve(t, route, "bot/rest-post-thread-2.json")
	d := testDriver(t, botID(t), r, nil)
	// The address starts inside the first part and ends inside the second.
	text := strings.Repeat("x", 1988) + "https://outside.example/" + strings.Repeat("q", 40)
	parts, err := d.confinedParts(text, nil, maxText)
	if err != nil || len(parts) != 2 {
		t.Fatalf("prepared parts = %q, %v", parts, err)
	}
	for i, part := range parts {
		m := surface.Message{Text: part}
		if i == len(parts)-1 {
			m.Choices = []surface.Choice{{Label: "Approve", Token: "fixture-approve"}, {Label: "Refuse", Token: "fixture-refuse"}}
		}
		ref, err := d.Post(context.Background(), surface.Conversation{Channel: "1", Thread: th}, "prepared-"+strconv.Itoa(i), m)
		if err != nil || ref.ID != id(payload(t, "bot/rest-post-thread-"+strconv.Itoa(i+1)+".json")["id"]) {
			t.Fatalf("part %d response = %+v, %v", i, ref, err)
		}
	}
	reqs := r.requests(route)
	if len(reqs) != len(parts) {
		t.Fatalf("driver split %d prepared parts into %d requests", len(parts), len(reqs))
	}
	for i, req := range reqs {
		body, _ := content(t, req)
		if body["content"] != parts[i] {
			t.Fatalf("driver changed a complete part: %#v", body)
		}
		components, _ := body["components"].([]any)
		if (len(components) != 0) != (i == len(parts)-1) {
			t.Fatalf("choices must appear only on the last part: %#v", body)
		}
	}
}
