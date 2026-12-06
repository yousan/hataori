package codex

import "strings"

// SharedLogin reads login status on stderr. The optional masked suffix is
// diagnostic text; no key or account data leaves the adapter.
func SharedLogin(out []byte) bool {
	s := strings.TrimSpace(string(out))
	const line = "Logged in using an API key"
	if s == line {
		return true
	}
	suffix, ok := strings.CutPrefix(s, line+" - ")
	return ok && suffix != "" && !strings.ContainsAny(suffix, "\r\n\t ") && strings.Contains(suffix, "***")
}
