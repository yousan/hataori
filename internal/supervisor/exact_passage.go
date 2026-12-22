package supervisor

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ExactPassage reports only whether question is an unchanged contiguous passage
// in currentHumanMessage, outside quoted lines and code. Both texts collapse
// runs of Unicode whitespace to one ASCII space and trim surrounding whitespace;
// no other characters are changed. The normalized question must be nonempty,
// valid UTF-8 and at most 500 bytes. A passage need not be a whole sentence or
// occur only once. Matching is literal and checks word edges and combining marks;
// it does not split letter/digit words or start inside a combining sequence.
// Han, Hiragana, Katakana, Thai, Lao, Khmer and Myanmar allow adjacent excerpts
// within those scripts, which do not require spaces between words.
// Selecting an excerpt does not preserve the surrounding meaning.
//
// This is NOT authorization. The caller must independently select only the
// current authorized human's decoded surface text as given to the session (never a transcript,
// wake or assembled context), check that the conversation is unmarked, and apply
// the separate visible-text validation. This helper neither performs those
// checks nor enables a lookup.
//
// Quoted lines begin with > after whitespace or list markers; >>> excludes the
// remaining text. A quote conservatively continues through the next blank
// physical line (only ASCII spaces/tabs), deliberately more broadly than the
// single-line quote rendering on some surfaces.
// Backtick runs delimit inline code. An inline span crossing a line break
// conservatively excludes the rest of the message. Runs of three
// or more backticks or tildes at the start of a line delimit fenced code.
// Indented code lines are excluded too. Unclosed code is conservatively excluded
// through the end of the message; escapes do not relax these exclusions. This
// is a conservative textual grammar, not a chat service's Markdown renderer.
// Raw HTML code blocks are outside this quoted/fenced/inline-code grammar.
// Fence closers allow at most three ASCII spaces of indentation. Indented or
// list-contained fences, ambiguous list indentation, and escaped or
// angle-contained backticks conservatively
// exclude the remaining message rather than guessing their container or pairing.
func ExactPassage(currentHumanMessage, question string) bool {
	if !utf8.ValidString(question) || !utf8.ValidString(currentHumanMessage) {
		return false
	}
	question = normalizePassageSpace(question)
	if question == "" || len(question) > 500 {
		return false
	}
	for _, passage := range exactPassageParts(currentHumanMessage) {
		if passageContainsWords(normalizePassageSpace(passage), question) {
			return true
		}
	}
	return false
}

// Check every occurrence: an embedded suffix can precede a whole-word match.
func passageContainsWords(passage, question string) bool {
	first, _ := utf8.DecodeRuneInString(question)
	if unicode.IsMark(first) {
		return false
	}
	for offset := 0; offset <= len(passage)-len(question); {
		i := strings.Index(passage[offset:], question)
		if i < 0 {
			return false
		}
		start := offset + i
		end := start + len(question)
		if passageTokenBoundary(passage, start) && passageTokenBoundary(passage, end) {
			return true
		}
		offset = start + 1
	}
	return false
}

func passageTokenBoundary(s string, at int) bool {
	if at == 0 || at == len(s) {
		return true
	}
	before, beforeSize := utf8.DecodeLastRuneInString(s[:at])
	after, afterSize := utf8.DecodeRuneInString(s[at:])
	if unicode.IsMark(after) || before == '\u200d' || after == '\u200d' ||
		after >= 0x1f3fb && after <= 0x1f3ff ||
		before >= 0x1f1e6 && before <= 0x1f1ff && after >= 0x1f1e6 && after <= 0x1f1ff ||
		passageWordContinues(before, after) {
		return false
	}
	if at+afterSize < len(s) {
		next, _ := utf8.DecodeRuneInString(s[at+afterSize:])
		if passageTokenJoiner(before, after, next) {
			return false
		}
	}
	if at-beforeSize > 0 {
		prev, _ := utf8.DecodeLastRuneInString(s[:at-beforeSize])
		if passageTokenJoiner(prev, before, after) {
			return false
		}
	}
	return true
}

func passageTokenJoiner(before, separator, after rune) bool {
	if separator == '\'' || separator == '\u2019' || separator == '\uff07' {
		if (unicode.IsLetter(before) || unicode.IsMark(before)) && unicode.IsLetter(after) {
			return true
		}
	}
	return unicode.IsPunct(separator) && unicode.IsDigit(before) && unicode.IsDigit(after)
}

func passageWordContinues(a, b rune) bool {
	word := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || unicode.Is(unicode.Pc, r)
	}
	return word(a) && word(b) && !(passageUnspacedScript(a) && passageUnspacedScript(b) && !unicode.IsDigit(a) && !unicode.IsDigit(b))
}

func passageUnspacedScript(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

func normalizePassageSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Keep excluded ranges as boundaries, rather than deleting them and accidentally
// joining words that were never a contiguous passage in the original message.
func exactPassageParts(s string) []string {
	var parts []string
	var part strings.Builder
	flush := func() {
		if part.Len() > 0 {
			parts = append(parts, part.String())
			part.Reset()
		}
	}
	var fence byte
	fenceLen, inlineLen := 0, 0
	quoted, excludedLine, angle := false, false, false
	// All Unicode line separators must be recognized before whitespace folding,
	// so a quote after CR, NEL, LS or PS cannot become ordinary matching text.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for start, end := 0, 0; start < len(s); start = end {
		end = len(s)
		if n := strings.IndexFunc(s[start:], passageLineBreak); n >= 0 {
			end = start + n
		}
		line := s[start:end]
		if start == 0 || s[start-1] == '\n' || s[start-1] == '\r' {
			excludedLine = false
		}
		// Broad line recognition is conservative for quote/fence openers,
		// but only real CR/LF boundaries may close a fence.
		physicalLine := (start == 0 || s[start-1] == '\n' || s[start-1] == '\r') &&
			(end == len(s) || s[end] == '\n' || s[end] == '\r')
		if end < len(s) {
			_, size := utf8.DecodeRuneInString(s[end:])
			end += size
		}
		if excludedLine {
			continue
		}
		trimmed, listCode := passageContainerText(line)
		if fenceLen > 0 {
			closer := strings.TrimLeft(line, " ")
			n := passageRun(closer, fence)
			if physicalLine && len(line)-len(closer) <= 3 && n >= fenceLen && strings.Trim(closer[n:], " \t") == "" {
				fence, fenceLen = 0, 0
			}
			continue
		}
		if physicalLine && strings.Trim(line, " \t") == "" {
			quoted = false
		}
		if strings.HasPrefix(trimmed, ">") {
			quoted = true
			flush()
			if strings.HasPrefix(trimmed, ">>>") {
				break
			}
			continue
		}
		if quoted {
			// A fence can end lazy quote continuation and span the next blank
			// line. Do not discard its opener and later expose its contents.
			if passageRun(trimmed, '`') >= 3 || passageRun(trimmed, '~') >= 3 {
				return parts
			}
			continue
		}
		// Deliberately recognize indented fences as well as indented code.
		for _, marker := range []byte{'`', '~'} {
			n := passageRun(trimmed, marker)
			if n >= 3 {
				// A same-line backtick pair is an inline code span.
				if marker == '`' && strings.Contains(trimmed[n:], strings.Repeat("`", n)) {
					break
				}
				flush()
				if trimmed != line {
					return parts
				}
				fence, fenceLen = marker, n
				break
			}
		}
		if fenceLen > 0 {
			continue
		}
		if listCode {
			flush()
			return parts
		}
		if passageIndentedCode(line) {
			excludedLine = true
			flush()
			continue
		}
		for i := 0; i < len(line); {
			if line[i] == '`' {
				if angle || (i > 0 && line[i-1] == '\\') {
					flush()
					return parts
				}
				n := passageRun(line[i:], '`')
				if inlineLen == 0 {
					flush()
					inlineLen = n
				} else if n == inlineLen {
					inlineLen = 0
				}
				i += n
				continue
			}
			if inlineLen == 0 {
				// Keep angle ambiguity sticky: a > may be inside an HTML
				// attribute, so it cannot safely restore backtick pairing.
				if line[i] == '<' {
					angle = true
				}
				part.WriteByte(line[i])
			}
			i++
		}
		if inlineLen > 0 {
			// A multiline span is ambiguous with block markup in later lines.
			// Its opening delimiter already flushed all eligible prefix text.
			return parts
		}
		part.WriteByte(' ')
	}
	flush()
	return parts
}

func passageRun(s string, marker byte) int {
	n := 0
	for n < len(s) && s[n] == marker {
		n++
	}
	return n
}

func passageLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', '\u0085', '\u2028', '\u2029':
		return true
	}
	return false
}

// List containers may nest and may contain quotes or fences. This is used only
// to detect exclusions; matching always retains the original message text.
func passageContainerText(line string) (string, bool) {
	s := strings.TrimLeftFunc(line, unicode.IsSpace)
	for len(s) > 0 {
		n := 0
		if strings.ContainsRune("-*+", rune(s[0])) {
			n = 1
		} else {
			for n < len(s) && s[n] >= '0' && s[n] <= '9' {
				n++
			}
			if n == 0 || n >= len(s) || (s[n] != '.' && s[n] != ')') {
				return s, false
			}
			n++
		}
		if n >= len(s) {
			return s, false
		}
		r, _ := utf8.DecodeRuneInString(s[n:])
		if !unicode.IsSpace(r) {
			return s, false
		}
		rest := strings.TrimLeftFunc(s[n:], unicode.IsSpace)
		// More than one ASCII space after a list marker may start indented
		// code. Refuse that physical line instead of tracking renderer columns.
		if s[n:len(s)-len(rest)] != " " {
			return rest, true
		}
		s = rest
	}
	return s, false
}

func passageIndentedCode(line string) bool {
	columns := 0
	for _, r := range line {
		switch r {
		case ' ':
			columns++
		case '\t':
			columns += 4 - columns%4
		default:
			return columns >= 4
		}
		if columns >= 4 {
			return true
		}
	}
	return false
}
