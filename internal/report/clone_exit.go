package report

import (
	"regexp"
	"strings"
)

// cloneExitForm is the workspace clone failure whose tail is only how the git
// process ended. Git's own stderr text is not covered: when git wrote anything
// the workspace maker reports that text instead, and it can echo remote
// messages, prompts or paths. The repository must already be the <url> marker.
var cloneExitForm = regexp.MustCompile(`^start: workspace: git clone <url> failed: (?:signal: (?:hangup|interrupt|quit|illegal instruction|aborted|bus error|floating point exception|killed|segmentation fault|broken pipe|alarm clock|terminated)|exit status [0-9]{1,3})$`)

// scpCloneHead is the start of the same failure when the repository is git's
// user@host:path address, which the workspace maker also accepts. The
// address must be exactly one match of the e-mail rule, so the sensitive pass
// rewrites all of it, and only it, to <email>.
var scpCloneHead = regexp.MustCompile(`^start: workspace: git clone [A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^\s<>"'@]+ failed: `)

const (
	cloneEmailHead = "start: workspace: git clone <email> failed: "
	cloneURLHead   = "start: workspace: git clone <url> failed: "
)

// cloneExit recognizes only the complete clone-exit form. scrubbed is the
// reason after the sensitive-syntax pass; original is the text before it.
// For a URL repository the match is the whole scrubbed reason, so the result
// is the input itself: every character of it was allowed by the pattern above.
// For a user@host:path repository the pass leaves <email>, which would tell
// the owner an e-mail address was removed. That form is recognized only when
// the original holds one such address and the scrubbed text differs from it
// only there; the result is rebuilt as the <url> form and must match it whole.
func cloneExit(original, scrubbed string) string {
	if cloneExitForm.MatchString(scrubbed) {
		return scrubbed
	}
	original = strings.TrimSpace(original)
	head := scpCloneHead.FindString(original)
	if head == "" {
		return ""
	}
	tail := original[len(head):]
	if scrubbed != cloneEmailHead+tail {
		return ""
	}
	if rebuilt := cloneURLHead + tail; cloneExitForm.MatchString(rebuilt) {
		return rebuilt
	}
	return ""
}
