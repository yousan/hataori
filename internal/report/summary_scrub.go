package report

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// summaryInputLimit bounds the text that is scrubbed. Only the first
// SummaryLimit characters of the result are shown, so this is far above need.
const summaryInputLimit = 16384

// Summary text is ordinary prose, so unlike Scrub it keeps the words and
// removes only sensitive syntax. These rules come first, then the shared ones.
var summarySyntax = []struct {
	re     *regexp.Regexp
	marker string
}{
	// Escaped or encoded forms hide a path or URL from the plain rules.
	{regexp.MustCompile(`\S*(?:%[0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4}|\\x[0-9A-Fa-f]{2})\S*`), "<encoded>"},
	// The path rule starts at the first slash, which leaves the directory name
	// before it (src/main.go became src<path>). Take that word with it.
	// An apostrophe inside the word (o'brien/notes) does not end it.
	{regexp.MustCompile(`[^\s<>"']+(?:'[^\s<>"']+)*<path>`), "<path>"},
	// The path rule takes a backslash only after a drive letter or as a UNC
	// prefix, so a relative Windows path (src\main.go, .\a\b, ..\a) is left.
	// Take the whole word, including any marker an earlier rule put in it
	// (src\main.go became src\<host>). Encoded forms were taken above. An
	// apostrophe between two characters (..\clients\o'brien) is part of the word.
	{regexp.MustCompile(`(?:[^\s"']+(?:'[^\s"']+)*)?\\(?:[^\s"']|'[^\s"'])*`), "<path>"},
	// 15 or more digits split by spaces, commas or dashes, such as a card number.
	{regexp.MustCompile(`\b[0-9](?:[ ,-]?[0-9]){14,}\b`), "<id>"},
	// KEY=value, such as an environment assignment with a short secret.
	{regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*=\S+`), "<assignment>"},
}

// ScrubSummary prepares an agent-written summary for the owner to review.
// It removes sensitive syntax (URLs, e-mail addresses, paths, long numbers,
// token-like strings, IP addresses, dotted host names, encoded forms and KEY=value
// assignments) and keeps ordinary prose readable. It also reduces the text to
// one line of printable characters without backticks, so it cannot leave the
// text block it is shown in.
//
// Words in prose are not checked. A name, a password written as a word, a
// repository name or a host name without a dot passes through. The prompt asks
// the agent to leave such things out, and the owner reviews the text before
// filing anything.
func ScrubSummary(raw string) string {
	if len(raw) > summaryInputLimit {
		raw = raw[:summaryInputLimit]
		for !utf8.ValidString(raw) { // Do not leave half of a character.
			raw = raw[:len(raw)-1]
		}
		// Drop the final word: half of a token is not recognizable as one.
		if i := strings.LastIndexFunc(raw, unicode.IsSpace); i >= 0 {
			raw = raw[:i]
		}
	}
	raw = strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			return '\''
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || !unicode.IsPrint(r):
			return -1
		}
		return r
	}, raw)
	s, _ := removeSensitive(strings.Join(strings.Fields(raw), " "), sensitive)
	s, _ = removeSensitive(s, summarySyntax)
	if s == "" {
		return "<empty>"
	}
	return s
}
