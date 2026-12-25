package report

import (
	"regexp"
	"strings"
)

// cloneExitForm is the workspace clone failure whose tail is only how the git
// process ended. When git wrote anything the workspace maker reports that text
// instead, and it can echo remote messages, prompts or paths: cloneRefusals
// names the few of those that say what to correct. The repository must already
// be the <url> marker.
var cloneExitForm = regexp.MustCompile(`^start: workspace: git clone <url> failed: (?:signal: (?:hangup|interrupt|quit|illegal instruction|aborted|bus error|floating point exception|killed|segmentation fault|broken pipe|alarm clock|terminated)|exit status [0-9]{1,3})$`)

// scpCloneHead is the start of the same failure when the repository is git's
// user@host:path address, the shape the workspace maker accepts (with the
// user required). The sensitive pass rewrites such an address to <email>, or
// to several markers when its path holds a www. name or an @, so the address
// is checked on the original text and never copied.
var scpCloneHead = regexp.MustCompile(`^start: workspace: git clone [A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^\s]+ failed: `)

// cloneRefusals are the last lines git writes when the repository cannot be
// reached, and what the report says in their place. The summaries are fixed:
// nothing git or the remote wrote is copied, only recognized.
var cloneRefusals = []struct {
	tail    *regexp.Regexp
	summary string
}{
	{regexp.MustCompile(`^` + remoteLines + `fatal: could not read (?:Username|Password) for '[^'\s]+': terminal prompts disabled$`),
		"it needs authentication, and git has no credentials for it on this machine"},
	{regexp.MustCompile(`^` + remoteLines + `fatal: Authentication failed for '[^'\s]+'$`),
		"it refused the credentials git has for it on this machine"},
	{regexp.MustCompile(`^` + remoteLines + `fatal: repository '[^'\s]+' not found$`),
		"repository not found"},
	// The end of what git says for ssh and file addresses, whatever the cause.
	{regexp.MustCompile(`^; Please make sure you have the correct access rights; and the repository exists\.$`),
		"it does not exist, or git has no access to it from this machine"},
	{regexp.MustCompile(`^error: cannot run ssh: No such file or directory; fatal: unable to fork$`),
		"ssh is not installed on this machine"},
}

// remoteLines is what the server said, before git's own line.
const remoteLines = `(?:remote: [^;\n]*; ){0,2}`

const cloneURLHead = "start: workspace: git clone <url> failed: "

// cloneExit recognizes only the complete clone-exit form and cloneRefusals. scrubbed is the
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
	if strings.HasPrefix(scrubbed, cloneURLHead) {
		// From the original: a scrubbed URL can take a separator with it.
		_, tail, _ := strings.Cut(original, " failed: ")
		return cloneRefusal(tail)
	}
	head := scpCloneHead.FindString(original)
	if head == "" {
		return ""
	}
	if rebuilt := cloneURLHead + original[len(head):]; cloneExitForm.MatchString(rebuilt) {
		return rebuilt
	}
	return cloneRefusal(original[len(head):])
}

// cloneRefusal is the report's text for a tail of cloneRefusals, "" for others.
func cloneRefusal(tail string) string {
	for _, r := range cloneRefusals {
		if r.tail.MatchString(tail) {
			return cloneURLHead + r.summary
		}
	}
	return ""
}
