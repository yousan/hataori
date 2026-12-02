package surface

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

const confinedTestRepo = "https://forge.example/owner/project"

// Synthetic formatter inputs and a deliberately isolated code renderer. These
// are not invented captures of a service's markup or API. Driver integration
// must separately prove its Verbatimer contract with actual service captures.
func confinedTestCode(s string) string {
	fence := "~~~"
	for strings.Contains(s, fence) {
		fence += "~"
	}
	return fence + "\n" + s + "\n" + fence
}

func confinedTestUncode(s string) (string, bool) {
	fence, rest, ok := strings.Cut(s, "\n")
	if !ok || len(fence) < 3 || strings.Trim(fence, "~") != "" || !strings.HasSuffix(rest, "\n"+fence) {
		return "", false
	}
	body := strings.TrimSuffix(rest, "\n"+fence)
	return body, !strings.Contains(body, fence)
}

func TestConfinedLinksForms(t *testing.T) {
	external := "https://outside.example/private?value=secret#part"
	for _, input := range []string{
		external, "<" + external + ">", "[label](" + external + ")",
		"![image](" + external + ")", "[label](" + external + ` "title")`,
		"# " + external, "`" + external + "`", "```\n" + external + "\n```",
		"[ref][id]\n[id]: " + external, "<a href=\"" + external + "\">label</a>",
		"//outside.example/private", "www.outside.example", "person@outside.example",
		"mailto:person@outside.example", "ftp://outside.example/file",
		"[https://outside.example](https://another.example)",
		"~~~\n~~~\n" + external, "\\`" + external + "`",
	} {
		t.Run(input, func(t *testing.T) {
			got, err := FormatConfinedLinks(input, []string{confinedTestRepo}, ConfinedLinkLimits{4096, 4096}, confinedTestCode)
			if err != nil || !reflect.DeepEqual(got, []string{confinedTestCode(input)}) {
				t.Fatalf("got %q, %v; want the complete form as code", got, err)
			}
		})
	}
}

func TestConfinedLinksAllowlist(t *testing.T) {
	for _, suffix := range []string{"", "/issues/123", "/pull/456", "/commit/abcdef0", "/commit/" + strings.Repeat("a", 40), "/actions/runs/789", "/runs/987"} {
		address := confinedTestRepo + suffix
		for _, form := range []string{address, "<" + address + ">", "[a label](" + address + ")", "![image](" + address + ")"} {
			t.Run(form, func(t *testing.T) {
				got, err := FormatConfinedLinks(form, []string{confinedTestRepo}, ConfinedLinkLimits{4096, 4096}, confinedTestCode)
				if err != nil {
					t.Fatal(err)
				}
				var live []string
				var restored strings.Builder
				for _, chunk := range got {
					if body, code := confinedTestUncode(chunk); code {
						restored.WriteString(body)
					} else {
						live = append(live, chunk)
						restored.WriteString(chunk)
					}
				}
				if !reflect.DeepEqual(live, []string{address}) || restored.String() != form {
					t.Fatalf("got %q, live %q, restored %q", got, live, restored.String())
				}
			})
		}
	}
}

func TestConfinedLinksRejectVariants(t *testing.T) {
	addresses := []string{
		confinedTestRepo + "?secret", confinedTestRepo + "?", confinedTestRepo + "#secret", confinedTestRepo + "#",
		confinedTestRepo + "/", confinedTestRepo + "/other", confinedTestRepo + "/issues/1/comments",
		confinedTestRepo + "/issues/1?secret", confinedTestRepo + "/issues/1#secret",
		confinedTestRepo + "/issues/0", confinedTestRepo + "/issues/01", confinedTestRepo + "/issues/-1",
		confinedTestRepo + "/pull/1/files", confinedTestRepo + "/commit/main", confinedTestRepo + "/commit/abcd",
		confinedTestRepo + "/actions/runs/1/jobs/2", confinedTestRepo + "/runs/1/extra",
		confinedTestRepo + "/../project", confinedTestRepo + "/issues%2f1", confinedTestRepo + "/issues/1%3fsecret",
		confinedTestRepo + ".git", confinedTestRepo + "-other", confinedTestRepo + "\\issues\\1",
		"https://forge.example.evil/owner/project", "https://forge.example:443/owner/project",
		"https://forge.example:8443/owner/project", "https://user@forge.example/owner/project",
		"https://forge.example@evil.example/owner/project", "http://forge.example/owner/project",
		"https://Forge.example/owner/project", "https://forge.example/Owner/project",
		"https://forge.example./owner/project", "https://fоrge.example/owner/project",
		"https://other.example/?url=" + confinedTestRepo,
		confinedTestRepo + "(secret)", confinedTestRepo + "@evil.example",
	}
	for _, address := range addresses {
		for _, form := range []string{address, "<" + address + ">", "[label](" + address + ")", "![image](" + address + ")"} {
			t.Run(form, func(t *testing.T) {
				got, err := FormatConfinedLinks(form, []string{confinedTestRepo}, ConfinedLinkLimits{4096, 4096}, confinedTestCode)
				if err != nil || !reflect.DeepEqual(got, []string{confinedTestCode(form)}) {
					t.Fatalf("got %q, %v; variant must remain entirely code", got, err)
				}
			})
		}
	}
	got, err := FormatConfinedLinks(confinedTestRepo, nil, ConfinedLinkLimits{4096, 4096}, confinedTestCode)
	if err != nil || !reflect.DeepEqual(got, []string{confinedTestCode(confinedTestRepo)}) {
		t.Fatalf("empty allowlist: %q, %v", got, err)
	}
}

func TestConfinedLinksSplitAfterClassification(t *testing.T) {
	inputs := []string{
		confinedTestRepo + "?secret=" + strings.Repeat("a", 100),
		"[label](" + confinedTestRepo + "/issues/1#secret)",
		"https://outside.example/" + confinedTestRepo,
		"before " + confinedTestRepo + " after https://outside.example",
		"` ``` ~~~ ~~~~ <https://outside.example> 😀日本語\r\n" + strings.Repeat("~", 50),
		strings.Repeat("x", 70) + confinedTestRepo,
	}
	for _, input := range inputs {
		for bound := 12; bound < 160; bound++ {
			limits := ConfinedLinkLimits{bound, bound - 2}
			got, err := FormatConfinedLinks(input, []string{confinedTestRepo}, limits, confinedTestCode)
			if err != nil {
				t.Fatalf("bound %d: %v", bound, err)
			}
			var restored strings.Builder
			for _, chunk := range got {
				if !utf8.ValidString(chunk) || len(chunk) > limits.Bytes || utf8.RuneCountInString(chunk) > limits.Runes {
					t.Fatalf("bound %d: oversized/invalid chunk %q", bound, chunk)
				}
				if body, code := confinedTestUncode(chunk); code {
					restored.WriteString(body)
				} else {
					if chunk != confinedTestRepo || input != inputs[3] {
						t.Fatalf("bound %d: unexpected live chunk %q from %q", bound, chunk, input)
					}
					restored.WriteString(chunk)
				}
			}
			if restored.String() != input {
				t.Fatalf("bound %d: lost input: %q", bound, restored.String())
			}
		}
	}
}

func TestConfinedLinksInvalidInput(t *testing.T) {
	for _, root := range []string{"", "https://forge.example/owner", confinedTestRepo + "/", confinedTestRepo + "?", confinedTestRepo + "#", "https://user@forge.example/owner/project", "https://forge.example:443/owner/project", "https://forge.example/../project", "https://forge.example/owner/%70roject"} {
		if got, err := FormatConfinedLinks("text", []string{root}, ConfinedLinkLimits{100, 100}, confinedTestCode); err == nil || got != nil {
			t.Fatalf("accepted invalid root %q: %q, %v", root, got, err)
		}
	}
	for _, limits := range []ConfinedLinkLimits{{0, 100}, {100, 0}, {-1, 100}, {1, 1}} {
		if got, err := FormatConfinedLinks("text", nil, limits, confinedTestCode); err == nil || got != nil {
			t.Fatalf("accepted invalid/unusable limits %v: %q, %v", limits, got, err)
		}
	}
	for _, renderer := range []func(string) string{nil, func(string) string { return "" }, func(string) string { return "\xff" }} {
		if got, err := FormatConfinedLinks("text", nil, ConfinedLinkLimits{100, 100}, renderer); err == nil || got != nil {
			t.Fatalf("accepted invalid renderer: %q, %v", got, err)
		}
	}
	if got, err := FormatConfinedLinks("\xff", nil, ConfinedLinkLimits{100, 100}, confinedTestCode); err == nil || got != nil {
		t.Fatalf("accepted invalid UTF-8: %q, %v", got, err)
	}
	if got, err := FormatConfinedLinks("", nil, ConfinedLinkLimits{100, 100}, confinedTestCode); err != nil || len(got) != 0 {
		t.Fatalf("empty input: %q, %v", got, err)
	}
}
