package report

import (
	"regexp"
	"strings"
)

// Names are either adapter-shaped identifiers or literal scrub markers. Neither
// proves registration; the context-free path always emits the fixed placeholder.
var settingsRefusalForm = regexp.MustCompile(`^(start|resume): runner: the agent "([a-z][a-z0-9-]{0,31}|<(?:agent|url|email|path|id|token|ip|host)>)" cannot start without the repository's settings; it was not started$`)

func settingsRefusal(reason string) string {
	m := settingsRefusalForm.FindStringSubmatch(reason)
	if m == nil {
		return ""
	}
	return settingsRefusalText(m[1], "<agent>")
}

func settingsRefusalText(operation, name string) string {
	return operation + `: runner: the agent "` + name + `" cannot start without the repository's settings; it was not started`
}

// scrubSettingsRefusal uses only the caller's trusted ReportIdentity. A matching
// name in prose alone cannot authorize disclosure, nor can a scrub marker be
// replaced with a name that was not present in the complete original form.
func scrubSettingsRefusal(reason, trustedName string) string {
	scrubbed := Scrub(reason)
	if !adapterName.MatchString(trustedName) {
		return scrubbed
	}
	for _, rule := range sensitive {
		if rule.re.MatchString(trustedName) {
			return scrubbed
		}
	}
	m := settingsRefusalForm.FindStringSubmatch(strings.TrimSpace(reason))
	if m == nil || m[2] != trustedName || scrubbed != settingsRefusalText(m[1], "<agent>") {
		return scrubbed
	}
	return settingsRefusalText(m[1], trustedName)
}
