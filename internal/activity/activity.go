// Package activity bounds and scrubs user-visible tool activity. It never
// reads files, environment, provider envelopes or hidden model messages.
package activity

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxEntry = 16 * 1024
const Marker = "\n[activity truncated]\n"

var bearer = regexp.MustCompile(`(?i)bearer\s+[^\s"',;}]+`)
var credentials = regexp.MustCompile(`(?i)(bearer\s+|(?:password|passwd|api[_-]?key|access[_-]?token|refresh[_-]?token|authorization|client[_-]?secret|[a-z_]*token|[a-z_]*secret[a-z_]*|aws_access_key_id)["']?\s*[=:]\s*["']?)[^\s"',;}]+`)
var token = regexp.MustCompile(`(?:sk-[A-Za-z0-9_-]{12,}|gh[pousr]_[A-Za-z0-9_]{12,}|github_pat_[A-Za-z0-9_]{12,})`)
var privateKey = regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z ]*PRIVATE KEY)-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
var jwt = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]+`)
var userinfo = regexp.MustCompile(`(https?://)[^/@\s]+:[^/@\s]+@`)

// Text is best-effort content redaction, not a guarantee that arbitrary
// tool output contains no secrets. Callers select only visible tool fields.
func Text(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = bearer.ReplaceAllString(s, "Bearer [redacted]")
	s = credentials.ReplaceAllString(s, "${1}[redacted]")
	s = token.ReplaceAllString(s, "[redacted]")
	s = privateKey.ReplaceAllString(s, "[private key redacted]")
	s = jwt.ReplaceAllString(s, "[redacted]")
	s = userinfo.ReplaceAllString(s, "${1}[redacted]@")
	return Limit(s, MaxEntry)
}

// Limit retains a UTF-8 prefix with an explicit marker, within max bytes.
func Limit(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max < len(Marker) {
		return ""
	}
	n := max - len(Marker)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + Marker
}

func private(k string) bool {
	k = strings.ToLower(k)
	for _, word := range []string{"token", "password", "passwd", "secret", "credential", "authorization", "cookie", "api_key", "apikey", "private_key", "reasoning", "thinking", "signature", "encrypted", "auth", "environment"} {
		if strings.Contains(k, word) {
			return true
		}
	}
	return k == "env" || k == "_meta"
}

// ToolAllowed omits authentication and cross-session content readers rather
// than publishing their inputs/results. Ordinary tools still need scrubbing.
func ToolAllowed(name string) bool {
	name = strings.ToLower(name)
	for _, word := range []string{"read_thread", "thread_events", "read_chat", "list_threads", "login", "signin", "sign_in", "oauth", "auth", "credential", "secret", "token", "password"} {
		if strings.Contains(name, word) {
			return false
		}
	}
	return true
}

// JSON renders an explicitly selected tool argument/result, removing sensitive
// named members recursively. Invalid JSON is omitted, never exported raw.
func JSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "[unreadable activity omitted]"
	}
	var scrub func(any) any
	scrub = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, v := range x {
				if private(k) {
					x[k] = "[redacted]"
				} else {
					x[k] = scrub(v)
				}
			}
		case []any:
			for i := range x {
				x[i] = scrub(x[i])
			}
		case string:
			return Text(x)
		}
		return v
	}
	b, _ := json.MarshalIndent(scrub(v), "", "  ")
	return Text(string(b))
}

var sensitiveOperation = regexp.MustCompile(`(?i)(\b(auth|login|signin|printenv|keychain)\b|(^|[ /])env([ ;|]|$)|\.env\b|\.ssh[/\\]|auth\.json|credentials[./\\]|credential[s]?\.json|/sessions/|/\.[^ /]+/projects/)`)

// SafeArguments refuses known credential, environment and private transcript
// operations. This is conservative and cannot recognize every secret-reading
// program; it complements field and content scrubbing, not sandbox authority.
func SafeArguments(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return len(raw) == 0 || string(raw) == "null"
	}
	var safe func(any) bool
	safe = func(v any) bool {
		switch x := v.(type) {
		case string:
			return !sensitiveOperation.MatchString(x)
		case map[string]any:
			for k, v := range x {
				if private(k) || !safe(v) {
					return false
				}
			}
		case []any:
			for _, v := range x {
				if !safe(v) {
					return false
				}
			}
		}
		return true
	}
	return safe(v)
}
