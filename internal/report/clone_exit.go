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
// user@host:path address, the shape the workspace maker accepts (with the
// user required). The sensitive pass rewrites such an address to <email>, or
// to several markers when its path holds a www. name or an @, so the address
// is checked on the original text and never copied.
var scpCloneHead = regexp.MustCompile(`^start: workspace: git clone [A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^\s]+ failed: `)

const cloneURLHead = "start: workspace: git clone <url> failed: "

// cloneExit recognizes only the complete clone-exit form. scrubbed is the
// reason after the sensitive-syntax pass; original is the text before it.
// For a URL repository the match is the whole scrubbed reason, so the result
// is the input itself: every character of it was allowed by the pattern above.
// For a user@host:path repository the result is rebuilt as the <url> form from
// the original's tail and must match that form whole, so it holds no input
// text other than one of the fixed tails.
func cloneExit(original, scrubbed string) string {
	if cloneExitForm.MatchString(scrubbed) {
		return scrubbed
	}
	original = strings.TrimSpace(original)
	head := scpCloneHead.FindString(original)
	if head == "" {
		return ""
	}
	if rebuilt := cloneURLHead + original[len(head):]; cloneExitForm.MatchString(rebuilt) {
		return rebuilt
	}
	return ""
}
