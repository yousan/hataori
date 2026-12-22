// Package report builds local, deliberately lossy failure report drafts.
package report

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const reasonLimit = 2000
const truncated = " <truncated>"

// Every replacement is a literal. Unknown prose is also removed: a terminal
// error can quote a prompt, a short password or a single-label host, none of
// which a pattern-only secret detector can reliably identify.
var sensitive = []struct {
	re     *regexp.Regexp
	marker string
}{
	{regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"']+|\bwww\.[^\s<>"']+`), "<url>"},
	{regexp.MustCompile(`[^\s<>"'@]+@[^\s<>"'@]+`), "<email>"},
	// An apostrophe between two characters belongs to the path (o'brien).
	{regexp.MustCompile(`(?i)(?:[a-z]:[\\/]|\\\\|/|~|\$\{?HOME\}?|%USERPROFILE%)(?:[^\s<>"']|'[^\s<>"'])*`), "<path>"},
	{regexp.MustCompile(`\b[0-9]{15,}\b`), "<id>"},
	{regexp.MustCompile(`[A-Za-z0-9_+=/-]{24,}`), "<token>"},
	{regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|[0-9a-fA-F]*:[0-9a-fA-F:]*:[0-9a-fA-F:%._-]*`), "<ip>"},
	{regexp.MustCompile(`(?i)\b[a-z0-9_-]+(?:\.[a-z0-9_-]+)+\b`), "<host>"},
}

// Recognize whole diagnostic forms, never vocabulary words inside arbitrary
// prose: a hostname or password can itself be a word such as "runner" or "login".
var confinedRefusal = regexp.MustCompile(`(?i)^(?:(?:start|resume): )?(?:runner: )?(?:[a-z][a-z0-9-]{0,22}: )?confined launch refused: requires the verified CLI [a-z][a-z0-9-]{0,22} <host>$`)

// The version-mismatch form of the same refusal. Both quoted and unquoted
// values must be one CLI name and one version (already rewritten to <host>),
// and the two names must agree, so no free text fits. Anything else, including
// "unrecognized output", falls through to redaction.
var confinedVersionRefusal = regexp.MustCompile(`(?i)^(?:(?:start|resume): )?(?:runner: )?(?:[a-z][a-z0-9-]{0,22}: )?confined launch refused: installed CLI "([a-z][a-z0-9-]{0,22}) <host>"; requires the verified CLI ([a-z][a-z0-9-]{0,22}) <host>$`)
var fileFailure = regexp.MustCompile(`(?i)^(?:open|stat|lstat|mkdir|chdir) <path>: (?:permission denied|no such file or directory)$`)

// Scrub removes sensitive syntax and all unrecognized free text. It neither
// reads the environment nor guesses the owner's home or machine name. This
// also covers relative/encoded paths, short secrets and conversation excerpts.
// Only complete known diagnostic forms become fixed summaries. All other
// input becomes a redaction marker and the kinds of sensitive syntax removed.
func Scrub(reason string) string {
	original := reason
	reason, markers := removeSensitive(reason, sensitive)
	reason = strings.TrimSpace(reason)
	if summary := settingsRefusal(reason); summary != "" {
		return summary
	}
	if summary := hostTimeout(original, reason); summary != "" {
		return summary
	}
	for _, known := range []string{
		"blocked at start", "cannot resume", "resumed another session",
		"the window took no input", "not delivered", "api_error", "unavailable",
		"crashed", "interrupted", "limit", "login", "context deadline exceeded", "context canceled",
	} {
		if strings.EqualFold(reason, known) {
			return known
		}
	}
	if confinedRefusal.MatchString(reason) {
		return "confined launch refused: requires the verified CLI <redacted>"
	}
	if m := confinedVersionRefusal.FindStringSubmatch(reason); m != nil && strings.EqualFold(m[1], m[2]) {
		return "confined launch refused: unverified CLI version: installed CLI <redacted>; requires the verified CLI <redacted>"
	}
	if fileFailure.MatchString(reason) {
		if strings.HasSuffix(strings.ToLower(reason), "permission denied") {
			return "file operation <path>: permission denied"
		}
		return "file operation <path>: no such file or directory"
	}
	if summary := cloneExit(original, reason); summary != "" {
		return summary
	}
	result := "<redacted>"
	if len(markers) > 0 {
		result += " " + strings.Join(markers, " ")
	}
	return cut(result, reasonLimit)
}

// removeSensitive replaces every match of the rules and reports which kinds
// of syntax it removed, in rule order.
func removeSensitive(s string, rules []struct {
	re     *regexp.Regexp
	marker string
}) (string, []string) {
	var markers []string
	for _, rule := range rules {
		if rule.re.MatchString(s) {
			markers = append(markers, rule.marker)
			s = rule.re.ReplaceAllString(s, rule.marker)
		}
	}
	return s, markers
}

func cut(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	r := []rune(s)
	return string(r[:limit-utf8.RuneCountInString(truncated)]) + truncated
}
