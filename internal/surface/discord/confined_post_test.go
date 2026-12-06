package discord

import (
	"strings"
	"testing"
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
