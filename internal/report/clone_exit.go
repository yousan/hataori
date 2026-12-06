package report

import "regexp"

// cloneExitForm is the workspace clone failure whose tail is only how the git
// process ended. Git's own stderr text is not covered: when git wrote anything
// the workspace maker reports that text instead, and it can echo remote
// messages, prompts or paths. The repository must already be the <url> marker.
var cloneExitForm = regexp.MustCompile(`^start: workspace: git clone <url> failed: (?:signal: (?:hangup|interrupt|quit|illegal instruction|aborted|bus error|floating point exception|killed|segmentation fault|broken pipe|alarm clock|terminated)|exit status [0-9]{1,3})$`)

// cloneExit recognizes only the complete clone-exit form after the
// sensitive-syntax pass. The match is the whole reason, so the result is the
// input itself: every character of it was allowed by the pattern above.
func cloneExit(scrubbed string) string {
	if cloneExitForm.MatchString(scrubbed) {
		return scrubbed
	}
	return ""
}
