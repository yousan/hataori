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

// unspaced reports a rune of a script written without spaces between words
// (Han, Kana, Thai, Lao, Khmer, Myanmar) or whose particles join the word
// before them (Hangul).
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
	s = dottedWord.ReplaceAllStringFunc(s, func(w string) string {
		if nonASCII(w) {
			return "<host>"
		}
		return w
	})
	// A marker takes the letters, marks and digits written against it. In an
	// unspaced script a first label cannot be told from the prose before it
	// (例え2.jp became 例え<host>, like 接続先は<host>), so the runs before a
	// marker, back to the previous marker, go with it. The run after a marker
	// with no dot between is kept as prose: no public top-level domain mixes
	// ASCII with such a script, and a dotted label in it was taken whole above
	// (example.comに接続 becomes <host>に接続, 接続先は例え2.jpです becomes
	// <host>です).
	return hostPart.ReplaceAllStringFunc(s, func(w string) string {
		type run struct {
			text     string
			unspaced bool
		}
		var runs []run
		rs := []rune(w)
		for i := 0; i < len(rs); {
			j, u := i+1, unspaced(rs[i])
			for j < len(rs) && (unspaced(rs[j]) || unicode.IsMark(rs[j]) && u) == u {
				j++
			}
			runs = append(runs, run{string(rs[i:j]), u})
			i = j
		}
		// A marker run written against an unspaced run takes every run back to
		// the previous marker: münchen例え2.jp is one label.
		drop := make([]bool, len(runs))
		for k := range runs {
			if k > 0 && runs[k-1].unspaced && strings.Contains(runs[k].text, "<host>") {
				for i := k - 1; i >= 0 && !strings.Contains(runs[i].text, "<host>"); i-- {
					drop[i] = true
				}
			}
		}
		var b strings.Builder
		for k, r := range runs {
			host := !r.unspaced && strings.Contains(r.text, "<host>")
			switch {
			case drop[k]:
			case host && (nonASCII(r.text) || k > 0 && runs[k-1].unspaced):
				b.WriteString("<host>")
			default:
				b.WriteString(r.text)
			}
		}
		return b.String()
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
