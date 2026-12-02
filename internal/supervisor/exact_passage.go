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
// occur only once. Matching is literal: edges need not be word or grapheme
// boundaries. Selecting an excerpt does not preserve the surrounding meaning.
//
// This is NOT authorization. The caller must independently select only the
// current authorized human's message as given to the session (never a transcript,
// wake or assembled context), check that the conversation is unmarked, and apply
// the separate visible-text validation. This helper neither performs those
// checks nor enables a lookup.
//
// Quoted lines begin with > after whitespace or list markers; >>> excludes the
// remaining text. A quote conservatively continues through the next blank line.
// Backtick runs delimit inline code, including multiline spans. Runs of three
// or more backticks or tildes at the start of a line delimit fenced code.
// Indented code lines are excluded too. Unclosed code is conservatively excluded
// through the end of the message; escapes do not relax these exclusions. This
// is a conservative textual grammar, not a chat service's Markdown renderer.
// An inline span meeting a block boundary excludes the rest of the message.
// Fence closers allow at most three ASCII spaces of indentation.
func ExactPassage(currentHumanMessage, question string) bool {
	if !utf8.ValidString(question) || !utf8.ValidString(currentHumanMessage) {
		return false
	}
	question = normalizePassageSpace(question)
	if question == "" || len(question) > 500 {
		return false
	}
	for _, passage := range exactPassageParts(currentHumanMessage) {
		if strings.Contains(normalizePassageSpace(passage), question) {
			return true
		}
	}
	return false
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
	quoted := false
	// All Unicode line separators must be recognized before whitespace folding,
	// so a quote after CR, NEL, LS or PS cannot become ordinary matching text.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for start, end := 0, 0; start < len(s); start = end {
		end = len(s)
		if n := strings.IndexFunc(s[start:], passageLineBreak); n >= 0 {
			end = start + n
		}
		line := s[start:end]
		// Broad line recognition is conservative for quote/fence openers,
		// but only real CR/LF boundaries may close a fence.
		physicalLine := (start == 0 || s[start-1] == '\n' || s[start-1] == '\r') &&
			(end == len(s) || s[end] == '\n' || s[end] == '\r')
		if end < len(s) {
			_, size := utf8.DecodeRuneInString(s[end:])
			end += size
		}
		trimmed := passageContainerText(line)
		// Do not let a block marker close a stale inline span and expose a
		// later code span. Ambiguous nesting fails closed for the remainder.
		if inlineLen > 0 && (strings.TrimSpace(line) == "" ||
			strings.HasPrefix(trimmed, ">") || passageIndentedCode(line) ||
			trimmed != strings.TrimLeftFunc(line, unicode.IsSpace) ||
			strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") ||
			strings.HasPrefix(trimmed, "===") || strings.HasPrefix(trimmed, "***") ||
			strings.HasPrefix(trimmed, "___") ||
			passageRun(trimmed, '`') >= 3 || passageRun(trimmed, '~') >= 3) {
			return parts
		}
		if fenceLen > 0 {
			closer := strings.TrimLeft(line, " ")
			n := passageRun(closer, fence)
			if physicalLine && len(line)-len(closer) <= 3 && n >= fenceLen && strings.Trim(closer[n:], " \t") == "" {
				fence, fenceLen = 0, 0
			}
			continue
		}
		if physicalLine && strings.TrimSpace(line) == "" {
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
			continue
		}
		// Detect fences independently of an earlier inline opener: a stray
		// backtick must not make a later fenced block eligible.
		// Deliberately recognize indented fences as well as indented code.
		for _, marker := range []byte{'`', '~'} {
			n := passageRun(trimmed, marker)
			if n >= 3 {
				// A same-line backtick pair is an inline code span.
				if marker == '`' && strings.Contains(trimmed[n:], strings.Repeat("`", n)) {
					break
				}
				flush()
				fence, fenceLen = marker, n
				break
			}
		}
		if fenceLen > 0 {
			continue
		}
		if passageIndentedCode(line) {
			flush()
			continue
		}
		for i := 0; i < len(line); {
			if line[i] == '`' {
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
				part.WriteByte(line[i])
			}
			i++
		}
		if inlineLen == 0 {
			part.WriteByte(' ')
		}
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
func passageContainerText(line string) string {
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
				return s
			}
			n++
		}
		if n >= len(s) {
			return s
		}
		r, _ := utf8.DecodeRuneInString(s[n:])
		if !unicode.IsSpace(r) {
			return s
		}
		s = strings.TrimLeftFunc(s[n:], unicode.IsSpace)
	}
	return s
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
