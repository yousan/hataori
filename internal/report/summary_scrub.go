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
	{regexp.MustCompile(`[^\s<>"']+<path>`), "<path>"},
	// The path rule takes a backslash only after a drive letter or as a UNC
	// prefix, so a relative Windows path (src\main.go, .\a\b, ..\a) is left.
	// Take the whole word, including any marker an earlier rule put in it
	// (src\main.go became src\<host>). Encoded forms were taken above.
	{regexp.MustCompile(`[^\s"']*\\[^\s"']*`), "<path>"},
	// 15 or more digits split by spaces, commas or dashes, such as a card number.
	{regexp.MustCompile(`\b[0-9](?:[ ,-]?[0-9]){14,}\b`), "<id>"},
	// KEY=value, such as an environment assignment with a short secret.
	{regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*=\S+`), "<assignment>"},
}

// The shared host rule knows only ASCII, so it leaves a host with a
// non-ASCII letter whole (café.example) or replaces only its ASCII part
// (münchen.de became mü<host>, xn--a.example.café became <host>é).
//
// hostPart is a <host> marker with the letters, marks, digits, '_' and '-' of
// the same word written against it. Only Latin, Greek and Cyrillic letters are
// taken, scripts whose words are split by spaces. In Han and Kana, written
// without spaces, and in Hangul, whose particles join the word before them,
// the letters against a marker are the surrounding prose (example.comに接続
// must stay <host>に接続).
var hostPart = regexp.MustCompile(`[\p{Latin}\p{Greek}\p{Cyrillic}\p{M}\p{N}_-]*<host>(?:[\p{Latin}\p{Greek}\p{Cyrillic}\p{M}\p{N}_-]|<host>)*`)

// dottedWord is letters, marks, digits, '_' and '-' in any script, or markers,
// split by at least one literal dot.
var dottedWord = regexp.MustCompile(`(?:[\p{L}\p{M}\p{N}_-]|<host>)+(?:\.(?:[\p{L}\p{M}\p{N}_-]|<host>)+)+`)

// removeNonASCIIHosts replaces with one <host> a host part or a dotted word
// that has a character outside ASCII. Words that are all ASCII are left as the
// shared rule made them.
func removeNonASCIIHosts(s string) string {
	host := func(w string) string {
		if strings.ContainsFunc(w, func(r rune) bool { return r > unicode.MaxASCII }) {
			return "<host>"
		}
		return w
	}
	return dottedWord.ReplaceAllStringFunc(hostPart.ReplaceAllStringFunc(s, host), host)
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
	s = removeNonASCIIHosts(s)
	s, _ = removeSensitive(s, summarySyntax)
	if s == "" {
		return "<empty>"
	}
	return s
}
