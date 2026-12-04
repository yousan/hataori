package supervisor

import (
	"strings"
	"testing"
)

// These are isolated inputs to a pure textual predicate, not invented service
// payloads, captured agent output, or evidence of attribution/authorization.
func TestExactPassage(t *testing.T) {
	for _, tc := range []struct {
		name, current, question string
		want                    bool
	}{
		{"whole", "How does rain form?", "How does rain form?", true},
		{"substring", "Please find how rain forms today.", "how rain forms", true},
		{"literal partial word", "Is this unsafe?", "safe?", false},
		{"literal partial grapheme", "cafe\u0301", "cafe", false},
		{"partial suffix", "safety", "safe", false},
		{"partial phrase", "look up the weather in Paris", "her in Pa", false},
		{"partial number start", "12345", "345", false},
		{"partial number end", "12345", "123", false},
		{"letter digit boundary", "v123", "123", false},
		{"digit letter boundary", "123v", "v", false},
		{"accent leading fragment", "cafe\u0301", "\u0301", false},
		{"after combining mark", "e\u0301clair", "clair", false},
		{"before word after combining mark", "e\u0301clair", "e\u0301", false},
		{"whole combining word", "try cafe\u0301 today", "cafe\u0301", true},
		{"later whole occurrence", "unsafe, safe", "safe", true},
		{"punctuation boundary", "(safe)", "safe", true},
		{"Han excerpt", "雨は降る", "雨", true},
		{"Japanese excerpt", "雨はなぜ降る？", "なぜ", true},
		{"Thai excerpt", "ภาษาไทย", "ภาษา", true},
		{"Lao excerpt", "ພາສາລາວ", "ພາສາ", true},
		{"Khmer excerpt", "ភាសាខ្មែរ", "ភាសា", true},
		{"Myanmar excerpt", "မြန်မာဘာသာ", "ဘာသာ", true},
		{"spaced script word", "서울특별시", "서울", false},
		{"Latin to unspaced script", "x雨", "雨", false},
		{"apostrophe suffix", "don't", "don", false},
		{"apostrophe prefix", "don't", "t", false},
		{"curly apostrophe", "writer’s", "writer", false},
		{"quoted word", "'safe'", "safe", true},
		{"whole contraction", "please don't go", "don't", true},
		{"decimal suffix", "1.5", "1", false},
		{"decimal prefix", "1.5", "5", false},
		{"numeric group", "1,000", "000", false},
		{"whole decimal", "value 1.5 today", "1.5", true},
		{"sentence punctuation", "safe. Next", "safe", true},
		{"identifier fragment", "make_safe", "safe", false},
		{"emoji joiner suffix", "👩‍🔬", "👩", false},
		{"emoji joiner prefix", "👩‍🔬", "🔬", false},
		{"emoji modifier", "👩🏽", "👩", false},
		{"flag fragment", "🇯🇵", "🇯", false},
		{"whole compound emoji", "try 👩🏽‍🔬 today", "👩🏽‍🔬", true},
		{"Arabic decimal", "٣٫١٤", "٣", false},
		{"Arabic numeric group", "١٬٠٠٠", "٠٠٠", false},
		{"fullwidth decimal", "１．５", "１", false},
		{"fullwidth apostrophe", "don＇t", "don", false},
		{"Thai digits", "๑๒๓", "๒๓", false},
		{"Lao digits", "໑໒໓", "໒໓", false},
		{"Khmer digits", "១២៣", "២៣", false},
		{"Myanmar digits", "၁၂၃", "၂၃", false},
		{"apostrophe numeric group", "1’000", "000", false},
		{"ASCII apostrophe numeric group", "1'000", "000", false},
		{"fullwidth apostrophe numeric group", "1＇000", "000", false},
		{"whole Unicode number", "value ٣٫١٤ today", "٣٫١٤", true},
		{"literal excerpt loses context", "not safe", "safe", true},
		{"repeated", "rain forms; rain forms", "rain forms", true},
		{"changed word", "how rain forms", "how snow forms", false},
		{"changed case", "how rain forms", "How rain forms", false},
		{"changed punctuation", "How does rain form?", "How does rain form!", false},
		{"joined passages", "rain falls and then snow melts", "rain falls snow melts", false},
		{"reordered", "rain then snow", "snow then rain", false},
		{"empty question", "rain", "", false},
		{"whitespace question", "rain", " \n\t", false},
		{"empty message", "", "rain", false},
		{"only prior message", "Please explain snow instead.", "How does rain form?", false},
		{"quoted prior message", "> How does rain form?\nPlease explain snow instead.", "How does rain form?", false},
		{"space runs", "how   rain\t forms", " how rain forms ", true},
		{"line breaks", "how\r\nrain\nforms", "how rain forms", true},
		{"question line breaks", "how rain forms", "how\r\nrain\tforms", true},
		{"blank lines are whitespace", "how\n\nrain forms", "how rain forms", true},
		{"unicode whitespace", "how\u00a0rain\u2003forms", "how rain forms", true},
		{"unicode words", "質問: 雨はなぜ降る？", "雨はなぜ降る？", true},
		{"unicode not folded", "café", "cafe\u0301", false},
		{"invalid question UTF8", "rain", "\xff", false},
		{"invalid message UTF8", "rain\xff", "rain", false},
		{"quote", "> rain forms", "rain forms", false},
		{"nested quote", "  >> rain forms", "rain forms", false},
		{"unicode indented quote", "\u2003> rain forms", "rain forms", false},
		{"multiline quote", ">>> outside\nrain forms", "rain forms", false},
		{"after quote", "> other text\n\nrain forms", "rain forms", true},
		{"both quoted and unquoted", "> rain forms\n\nrain forms", "rain forms", true},
		{"quote cannot join", "rain\n> unrelated\nforms", "rain forms", false},
		// A blank line ends the quote, so only the quote-boundary flush keeps
		// the text before it from joining the text after it.
		{"quote cannot join after blank", "rain\n> unrelated\n\nforms", "rain forms", false},
		{"quote cannot join after blank, words", "how\n> x\n\ndoes rain form", "how does rain form", false},
		{"inline", "`rain forms`", "rain forms", false},
		{"double inline", "``rain ` forms``", "rain", false},
		{"triple inline", "```rain forms```", "rain forms", false},
		{"after inline", "`other` rain forms", "rain forms", true},
		{"before inline", "rain forms `other`", "rain forms", true},
		{"inline cannot join", "rain `other` forms", "rain forms", false},
		{"inline cannot join bytes", "rain`other`forms", "rainforms", false},
		{"multiline inline", "before `other\nrain forms\nother` after", "rain forms", false},
		{"unclosed inline", "before `rain forms", "rain forms", false},
		{"escaped delimiter parity", "\\`x` rain forms `y`", "rain forms", false},
		{"escaped delimiter before inline", "\\` prefix `rain forms`", "rain forms", false},
		{"angle ambiguity stays sticky", "<b>x</b> `y` rain forms", "rain forms", false},
		{"prefix before angle ambiguity", "rain forms <a title=\"> `x`", "rain forms", true},
		{"quoted HTML comment backtick", "<!-- > ` --> `rain forms`", "rain forms", false},
		{"single quote attribute backtick", "<a title='>`'> x `rain forms`", "rain forms", false},
		{"backtick after quoted angle closer", "<a title=\"> `\"> prefix `rain forms`", "rain forms", false},
		{"backtick in multiline angle", "<a\n title=`> x `rain forms`", "rain forms", false},
		{"backtick in angle", "<https://example.invalid/`> x `rain forms`", "rain forms", false},
		{"list fence dedent", "- ```\n  other\n```\nrain forms\n```", "rain forms", false},
		{"continued list fence dedent", "- a\n\n  ```\n  other\n```\nrain forms\n```", "rain forms", false},
		{"list fence interrupted", "- ```\nfoo\n  ```\nrain forms", "rain forms", false},
		{"list indented code", "-     rain forms", "rain forms", false},
		{"ordered list indented code", "1.     rain forms", "rain forms", false},
		{"list tab indented code", "-\t  rain forms", "rain forms", false},
		{"escaped delimiter conservative", "\\`rain forms`", "rain forms", false},
		{"fenced", "```text\nrain forms\n```", "rain forms", false},
		{"unclosed fence", "```text\nrain forms", "rain forms", false},
		{"tilde fence", "~~~text\nrain forms\n~~~", "rain forms", false},
		{"long fence", "````text\n```\nrain forms\n````", "rain forms", false},
		{"list marker inside fence", "~~~\n- ~~~\nrain forms\n~~~", "rain forms", false},
		{"wrong fence marker", "~~~\n```\nrain forms\n~~~", "rain forms", false},
		{"closing fence text", "~~~\n~~~ not a closer\nrain forms\n~~~", "rain forms", false},
		{"after fence", "```text\nother\n```\nrain forms", "rain forms", true},
		{"longer closing fence", "~~~text\nother\n~~~~\nrain forms", "rain forms", true},
		{"fence cannot join", "rain\n```\nother\n```\nforms", "rain forms", false},
		{"fence interrupts lazy quote", "> other\n```\n\nrain forms", "rain forms", false},
		{"tilde interrupts lazy quote", "> other\n~~~\n\nrain forms\n~~~", "rain forms", false},
		{"list fence interrupts lazy quote", "> other\n- ```\n\n  rain forms", "rain forms", false},
		{"quoted fence", "> ```\n\nrain forms", "rain forms", true},
		{"quote inside fence", "```\n> ```\nrain forms\n```", "rain forms", false},
		{"lazy quote", "> other\nrain forms", "rain forms", false},
		{"list quote", "- > rain forms", "rain forms", false},
		{"ordered list quote", "1. > rain forms", "rain forms", false},
		{"nested list quote", "- 1) > rain forms", "rain forms", false},
		{"list tilde fence", "- ~~~text\nrain forms\n~~~", "rain forms", false},
		{"stray inline before fence", "prefix ```unfinished\n```\nrain forms\n```", "rain forms", false},
		{"stray single before fence", "prefix `unfinished\n~~~\n` rain forms\n~~~", "rain forms", false},
		{"stale inline across fence", "prefix `unfinished\n~~~\nother\n~~~\n`rain forms`", "rain forms", false},
		{"stale inline across quote", "prefix `unfinished\n> other\n\n`rain forms`", "rain forms", false},
		{"stale inline across indent", "prefix `unfinished\n    other\n`rain forms`", "rain forms", false},
		{"stale inline across list", "prefix `unfinished\n- `rain forms`", "rain forms", false},
		{"stale inline across heading", "prefix `unfinished\n# `rain forms`", "rain forms", false},
		{"stale inline across short setext", "prefix `unfinished\n-\n`rain forms`", "rain forms", false},
		{"stale inline across equal setext", "prefix `unfinished\n=\n`rain forms`", "rain forms", false},
		{"stale inline across spaced rule", "prefix `unfinished\n_ _ _\n`rain forms`", "rain forms", false},
		{"multiline inline conservative tail", "prefix `code\nends` rain forms", "rain forms", false},
		{"multiline inline eligible prefix", "rain forms `code\nends`", "rain forms", true},
		{"unicode blank does not end quote", "> other\n\u2003\nrain forms", "rain forms", false},
		{"ASCII blank ends quote", "> other\n \t \nrain forms", "rain forms", true},
		{"stale inline across rule", "prefix `unfinished\n---\n`rain forms`", "rain forms", false},
		{"stale inline across blank", "prefix `unfinished\n\n`rain forms`", "rain forms", false},
		{"stale inline before triple span", "prefix `unfinished\n```other ` rain forms```", "rain forms", false},
		{"indented fence closer", "~~~\n    ~~~\nrain forms\n~~~", "rain forms", false},
		{"tab fence closer", "~~~\n\t~~~\nrain forms\n~~~", "rain forms", false},
		{"unicode fence closer", "~~~\n\u2003~~~\nrain forms\n~~~", "rain forms", false},
		{"unicode fence suffix", "~~~\n~~~\u00a0\nrain forms\n~~~", "rain forms", false},
		{"three spaces fence closer", "~~~\nother\n   ~~~\nrain forms", "rain forms", true},
		{"mixed indentation", " \train forms", "rain forms", false},
		{"mixed indentation two spaces", "  \train forms", "rain forms", false},
		{"plain list", "- rain forms", "rain forms", true},
		{"no visibility claim", "rain\u200bforms", "rain\u200bforms", true},
		{"indented code", "    rain forms", "rain forms", false},
		{"tab indented code", "\train forms", "rain forms", false},
		{"indented cannot join", "rain\n    other\nforms", "rain forms", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExactPassage(tc.current, tc.question); got != tc.want {
				t.Errorf("ExactPassage(%q, %q) = %v, want %v", tc.current, tc.question, got, tc.want)
			}
		})
	}
}

func TestExactPassageByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name, question string
		want           bool
	}{
		{"500 ASCII bytes", strings.Repeat("a", 500), true},
		{"501 ASCII bytes", strings.Repeat("a", 501), false},
		{"500 UTF8 bytes", strings.Repeat("雨", 166) + "ab", true},
		{"501 UTF8 bytes", strings.Repeat("雨", 167), false},
		{"500 after folding", strings.Repeat("a", 249) + " \n\t " + strings.Repeat("b", 250), true},
		{"501 after folding", strings.Repeat("a", 250) + " \n\t " + strings.Repeat("b", 250), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The whole message may exceed 500 bytes; only the question is bounded.
			current := strings.Repeat("prefix ", 100) + normalizePassageSpace(tc.question) + " suffix"
			if got := ExactPassage(current, tc.question); got != tc.want {
				t.Errorf("normalized bytes %d: got %v, want %v", len(normalizePassageSpace(tc.question)), got, tc.want)
			}
		})
	}
}

func TestExactPassageLineBoundaries(t *testing.T) {
	for _, separator := range []string{"\n", "\r\n", "\r", "\v", "\f", "\u0085", "\u2028", "\u2029"} {
		t.Run("separator "+separator, func(t *testing.T) {
			if !ExactPassage("rain"+separator+"forms", "rain forms") {
				t.Error("ordinary line break did not normalize")
			}
			if ExactPassage("ordinary"+separator+"> rain forms", "rain forms") {
				t.Error("quoted text became eligible after a line break")
			}
			if separator != "\n" && separator != "\r" && separator != "\r\n" &&
				(ExactPassage("~~~\nother"+separator+"~~~\nrain forms\n~~~", "rain forms") ||
					ExactPassage("~~~\n~~~"+separator+"junk\nrain forms\n~~~", "rain forms")) {
				t.Error("non-CR/LF boundary closed a fence")
			}
			if separator != "\n" && separator != "\r" && separator != "\r\n" &&
				(ExactPassage("> other\n"+separator+"rain forms", "rain forms") ||
					ExactPassage("> other"+separator+"\nrain forms", "rain forms")) {
				t.Error("non-CR/LF boundary ended a lazy quote")
			}
			if separator != "\n" && separator != "\r" && separator != "\r\n" &&
				ExactPassage("    other"+separator+"rain forms", "rain forms") {
				t.Error("non-CR/LF boundary ended an indented code line")
			}
			if ExactPassage("rain"+separator+"> excluded"+separator+"forms", "rain forms") {
				t.Error("joined passages across a quoted line")
			}
			if ExactPassage("rain"+separator+"> excluded\n\nforms", "rain forms") {
				t.Error("joined passages across a quote ended by a blank line")
			}
		})
	}
}
