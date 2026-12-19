package surface

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ConfinedLinkLimits bounds each complete output message, including the code
// renderer's delimiters, and the total message count. All limits must be
// positive. A byte bound also bounds UTF-16 code units for surfaces that count
// those instead of runes.
type ConfinedLinkLimits struct {
	Bytes    int
	Runes    int
	Messages int
}

// FormatConfinedLinks prepares independent messages for a confined post. Only
// exact repository URLs and their issue, pull, commit and check-run addresses
// may appear outside code. repositories contains canonical HTTPS repository
// roots (two path segments, no trailing slash). It is trusted scope input, never
// inferred from the text. No URL is resolved or fetched.
//
// Everything else, including unknown link syntax, is displayed verbatim. This
// deliberately does not interpret arbitrary service markup. Masked addresses
// remain visible. verbatim must be a pure, nonempty, monotonically sized code
// renderer satisfying Verbatimer's contract, even for partial input containing
// delimiters. Each returned message is complete: callers must not split it
// again or concatenate it with untrusted markup. An allowed URL too long for a
// message is displayed as code instead of becoming a truncated live link.
// Whitespace and markup around links are preserved as separate code messages;
// these count toward Messages too. Exceeding any unsatisfiable limit returns
// an error with no partial output. Punctuation-adjacent and unknown forms stay
// code rather than guessing where a service would end their address.
//
// This helper does not select confined threads, post messages, suppress previews
// or establish anything about a service's crawler.
func FormatConfinedLinks(text string, repositories []string, limits ConfinedLinkLimits, verbatim func(string) string) ([]string, error) {
	if limits.Bytes <= 0 || limits.Runes <= 0 || limits.Messages <= 0 || verbatim == nil || !utf8.ValidString(text) {
		return nil, errors.New("confined links: invalid limits, renderer or UTF-8")
	}
	roots := make(map[string]bool, len(repositories))
	for _, root := range repositories {
		if !confinedRepository(root) {
			return nil, errors.New("confined links: invalid repository URL")
		}
		roots[root] = true
	}
	fits := func(s string) bool {
		return len(s) <= limits.Bytes && utf8.RuneCountInString(s) <= limits.Runes
	}
	var messages []string
	appendMessage := func(message string) error {
		if len(messages) >= limits.Messages {
			return errors.New("confined links: message count exceeds output limit")
		}
		messages = append(messages, message)
		return nil
	}
	code := func(s string) error {
		for s != "" {
			// Bound the search by the message limits, not the whole input.
			ends := []int{0}
			for i, r := range s {
				end := i + utf8.RuneLen(r)
				if end > limits.Bytes || len(ends) > limits.Runes {
					break
				}
				ends = append(ends, end)
			}
			lo, hi := 1, len(ends)-1
			best, rendered := 0, ""
			for lo <= hi {
				mid := lo + (hi-lo)/2
				candidate := verbatim(s[:ends[mid]])
				if candidate != "" && utf8.ValidString(candidate) && fits(candidate) {
					best, rendered = mid, candidate
					lo = mid + 1
				} else {
					hi = mid - 1
				}
			}
			if best == 0 {
				return errors.New("confined links: code cannot fit output limits")
			}
			if err := appendMessage(rendered); err != nil {
				return err
			}
			s = s[ends[best]:]
		}
		return nil
	}
	start := 0
	for _, match := range confinedLinkForms.FindAllStringSubmatchIndex(text, -1) {
		// Recognize whole forms only. Never promote an allowed-looking suffix
		// inside another URL, or a prefix before a query, fragment or extra path.
		if !confinedBoundary(text, match[0], true) || !confinedBoundary(text, match[1], false) {
			continue
		}
		left, right := match[0], match[1]
		for group := 2; group < len(match); group += 2 {
			if match[group] >= 0 {
				left, right = match[group], match[group+1]
				break
			}
		}
		address := text[left:right]
		if !confinedAllowedURL(address, roots) || !fits(address) {
			continue
		}
		if err := code(text[start:left]); err != nil {
			return nil, err
		}
		if err := appendMessage(address); err != nil {
			return nil, err
		}
		start = right
	}
	if err := code(text[start:]); err != nil {
		return nil, err
	}
	return messages, nil
}

// These are isolated textual forms, not a parser for service or agent payloads.
// Unrecognized forms are still safe because they remain entirely in code.
var confinedLinkForms = regexp.MustCompile(`https://[^\s]+|<(https://[^\s<>]+)>|!?\[[^\]\r\n]*\]\((https://[^\s()]+)\)`)
var confinedRepoPath = regexp.MustCompile(`^/[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
var confinedRepoHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
var confinedResourcePath = regexp.MustCompile(`^/(issues/[1-9][0-9]*|pull/[1-9][0-9]*|commit/([0-9a-fA-F]{7,40}|[0-9a-fA-F]{64})|runs/[1-9][0-9]*)$`)

func confinedBoundary(text string, at int, before bool) bool {
	if before {
		if at == 0 {
			return true
		}
		r, _ := utf8.DecodeLastRuneInString(text[:at])
		return unicode.IsSpace(r)
	}
	if at == len(text) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text[at:])
	return unicode.IsSpace(r)
}

func confinedRepository(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && len(u.Host) <= 253 && confinedRepoHost.MatchString(u.Host) &&
		u.User == nil && u.Port() == "" && !strings.Contains(u.Host, ":") &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		!strings.ContainsAny(raw, "?#%\\") && u.RawPath == "" &&
		u.String() == raw && confinedRepoPath.MatchString(u.Path)
}

func confinedAllowedURL(address string, roots map[string]bool) bool {
	// Compare raw bytes, not normalized URL paths/hosts. In particular a
	// query, empty fragment, userinfo, port or encoded separator is never
	// stripped to manufacture a permitted address.
	if strings.ContainsAny(address, "?#%\\") {
		return false
	}
	if roots[address] {
		return true
	}
	for root := range roots {
		if strings.HasPrefix(address, root+"/") && confinedResourcePath.MatchString(address[len(root):]) {
			return true
		}
	}
	return false
}
