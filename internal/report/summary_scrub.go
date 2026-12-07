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
// hostPart is a <host> marker with the letters, marks, digits, '_' and '-'
// written against it.
var hostPart = regexp.MustCompile(`[\p{L}\p{M}\p{N}_-]*<host>(?:[\p{L}\p{M}\p{N}_-]|<host>)*`)

// dottedWord is letters, marks, digits, '_' and '-' in any script, or markers,
// split by at least one literal dot.
var dottedWord = regexp.MustCompile(`(?:[\p{L}\p{M}\p{N}_-]|<host>)+(?:\.(?:[\p{L}\p{M}\p{N}_-]|<host>)+)+`)

// labelEnd is a run of letters, marks, digits, '_', '-' and markers that ends in
// a marker at the end of a word: before a space, punctuation, a closing bracket
// or the end of the text. A host whose first label starts in an unspaced
// script ends like this (例え2.jp became 例え<host>); a host inside unspaced
// prose does not (example.comに接続).
var labelEnd = regexp.MustCompile(`((?:[\p{L}\p{M}\p{N}_-]|<host>)*<host>)([\s.,;:!?)\]'"」』）】〕]|$)`)

// unspaced reports a rune of a script written without spaces between words
// (Han, Kana, Thai, Lao, Khmer, Myanmar) or whose particles join the word
// before them (Hangul). Next to a marker, such letters are the surrounding
// prose (example.comに接続 must stay <host>に接続), not part of the host.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
		unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar) ||
		(r >= 0x3000 && r <= 0x30ff) || (r >= 0xff66 && r <= 0xff9f) // CJK symbols and kana marks, half-width kana
}

func nonASCII(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}

// removeNonASCIIHosts replaces with one <host> each host that has a character
// outside ASCII. Words that are all ASCII are left as the shared rule made
// them.
func removeNonASCIIHosts(s string) string {
	// A marker takes the letters against it, except runs in unspaced scripts,
	// which stay as prose (東京mü<host>に becomes 東京<host>に).
	s = hostPart.ReplaceAllStringFunc(s, func(w string) string {
		var b strings.Builder
		rs := []rune(w)
		for i := 0; i < len(rs); {
			j, u := i+1, unspaced(rs[i])
			for j < len(rs) && (unspaced(rs[j]) || unicode.IsMark(rs[j]) && u) == u {
				j++
			}
			if seg := string(rs[i:j]); !u && strings.Contains(seg, "<host>") && nonASCII(seg) {
				b.WriteString("<host>")
			} else {
				b.WriteString(seg)
			}
			i = j
		}
		return b.String()
	})
	s = dottedWord.ReplaceAllStringFunc(s, func(w string) string {
		if nonASCII(w) {
			return "<host>"
		}
		return w
	})
	// A word that ends in a marker is one host even when it starts in an
	// unspaced script: 例え2.jp becomes <host>, 接続先：例え2.jp becomes
	// 接続先：<host>. Letters before the marker cannot be told from prose, so an
	// unspaced clause that ends in a host (接続先はexample.com) goes with it. A
	// label followed by unspaced prose (接続先は例え2.jpです) is left.
	return labelEnd.ReplaceAllStringFunc(s, func(w string) string {
		m := labelEnd.FindStringSubmatch(w)
		if m[1] == "<host>" || !nonASCII(m[1]) {
			return w
		}
		return "<host>" + m[2]
	})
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
