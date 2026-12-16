package slack

import (
	"strings"
	"unicode"
)

// decodeInboundText turns the `text` field of a received Slack message into the
// already-decoded text that inboundAddressMessage.Text expects. It is a pure
// formatter: it performs no lookup and yields no author, permission, call or
// mention fact.
//
// One left-to-right pass over the wire bytes applies exactly two rules:
//
//   - A wrapper `<http://...>` or `<https://...>` with no `|` label and no
//     whitespace or control character becomes the URL it wraps. Entities inside
//     it are decoded once, as elsewhere.
//   - The entities `&amp;`, `&lt;` and `&gt;` become `&`, `<` and `>`.
//
// Everything else is copied byte for byte: ordinary text, Unicode (valid or
// not), line breaks and code spans or fences, which Slack escapes like any other
// text. Mention tokens (`<@...>`, `<#...>`, `<!...>`), labelled links and any
// other markup stay literal and unchanged, so no text is lost and no display
// name is guessed. A `<` without a matching `>` before the next `<` is copied as
// a literal `<` and scanning continues after it.
//
// Decoded bytes are written out and never scanned again, so an escaped literal
// such as `&lt;@U1&gt;` never becomes a link or a mention here. The result can
// therefore contain a literal that looks like a mention token: it must not be
// parsed for markup again, and mention facts come from elsewhere.
func decodeInboundText(wire string) string {
	var b strings.Builder
	b.Grow(len(wire))
	for i := 0; i < len(wire); {
		switch wire[i] {
		case '&':
			if r, n := inboundTextEntity(wire[i:]); n > 0 {
				b.WriteByte(r)
				i += n
				continue
			}
		case '<':
			if end := strings.IndexAny(wire[i+1:], "<>"); end >= 0 && wire[i+1+end] == '>' {
				inner := wire[i+1 : i+1+end]
				if inboundTextURL(inner) {
					b.WriteString(decodeInboundTextEntities(inner))
				} else {
					b.WriteString(wire[i : i+end+2])
				}
				i += end + 2
				continue
			}
		}
		b.WriteByte(wire[i])
		i++
	}
	return b.String()
}

// inboundTextURL reports whether the inside of a wrapper is a bare web URL.
func inboundTextURL(inner string) bool {
	rest, ok := strings.CutPrefix(inner, "https://")
	if !ok {
		rest, ok = strings.CutPrefix(inner, "http://")
	}
	return ok && rest != "" && !strings.ContainsFunc(inner, func(r rune) bool {
		return r == '|' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// decodeInboundTextEntities decodes only the three entities, once.
func decodeInboundTextEntities(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if r, n := inboundTextEntity(s[i:]); n > 0 {
			b.WriteByte(r)
			i += n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// inboundTextEntity returns the character for an entity at the start of s and
// its length, or a zero length when s does not start with one of the three.
func inboundTextEntity(s string) (byte, int) {
	for _, e := range [...]struct {
		wire string
		char byte
	}{{"&amp;", '&'}, {"&lt;", '<'}, {"&gt;", '>'}} {
		if strings.HasPrefix(s, e.wire) {
			return e.char, len(e.wire)
		}
	}
	return 0, 0
}
