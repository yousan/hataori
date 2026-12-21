package surface

// ConfinedPost requests link-safe rendering of the complete text, before any
// service-specific split, and suppression of previews on every post or edit.
// Repositories is a trusted scope allowlist of canonical HTTPS repository URLs.
// A nil policy leaves ordinary output unchanged; an empty allowlist makes
// every address code. This is a delivery policy, never service/agent input.
type ConfinedPost struct {
	Repositories []string
}
