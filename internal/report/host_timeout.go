package report

import (
	"regexp"
	"strings"
	"time"
)

// hostTimeoutForm is the one complete form the runner returns when the host of
// a session's earlier agent is still running after the wait for it ended. The
// duration is matched loosely here and validated by hostTimeout.
var hostTimeoutForm = regexp.MustCompile(`^(start|resume): runner: session ([0-9]{1,12}): its host is still running after (\S{1,32})$`)

// goDuration is what time.Duration's String method prints for a positive value.
var goDuration = regexp.MustCompile(`^(?:[0-9]{1,10}(?:\.[0-9]{1,9})?(?:ns|us|µs|ms|s|m|h)){1,6}$`)

// hostTimeout recognizes only the complete host-still-running form. scrubbed is
// the reason after the sensitive-syntax pass; original is the text before it.
// Both must match: the pass rewrites a fractional duration such as 1.5s into a
// host marker, so the duration is validated on the original, and anything that
// does not parse as a positive Go duration leaves the reason unrecognized. The
// result is rebuilt from the validated parts; no input text is copied other than
// the operation word, the session number as <n> and the duration (or <duration>
// where it contains a dot, which the sensitive pass would rewrite).
func hostTimeout(original, scrubbed string) string {
	s := hostTimeoutForm.FindStringSubmatch(scrubbed)
	o := hostTimeoutForm.FindStringSubmatch(strings.TrimSpace(original))
	if s == nil || o == nil || s[1] != o[1] || !goDuration.MatchString(o[3]) {
		return ""
	}
	if d, err := time.ParseDuration(o[3]); err != nil || d <= 0 {
		return ""
	}
	duration := o[3]
	if strings.Contains(duration, ".") {
		duration = "<duration>"
	} else if s[3] != duration {
		return ""
	}
	return o[1] + ": runner: session <n>: its host is still running after " + duration
}
