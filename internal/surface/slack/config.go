package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Settings is the Slack driver's section of the instance configuration.
// Decoding it neither loads tokens nor verifies the configured service identity.
type Settings struct {
	BotTokenFile string `json:"bot_token_file"`
	AppTokenFile string `json:"app_token_file"`
	TeamID       string `json:"team_id"`
	BotID        string `json:"bot_id"`
}

// DecodeSettings validates an offline configuration before any file or network
// access. Keys are exact and unique; all four values must be nonempty strings.
// Token files are single, unambiguous names, never paths. Future token loading
// must independently confine reads to the configuration directory.
func DecodeSettings(data []byte) (Settings, error) {
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return Settings{}, errors.New("slack: settings: expected an object")
	}
	fields := map[string]*string{
		"bot_token_file": &s.BotTokenFile,
		"app_token_file": &s.AppTokenFile,
		"team_id":        &s.TeamID,
		"bot_id":         &s.BotID,
	}
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return Settings{}, errors.New("slack: settings: invalid object key")
		}
		key, ok := tok.(string)
		if !ok {
			return Settings{}, errors.New("slack: settings: expected a field name")
		}
		dst, ok := fields[key]
		if !ok {
			return Settings{}, fmt.Errorf("slack: settings: unknown field %q", key)
		}
		if seen[key] {
			return Settings{}, fmt.Errorf("slack: settings: %q: duplicate field", key)
		}
		seen[key] = true
		// Do not include decoder errors or supplied values: either could contain
		// a token mistakenly placed in the configuration instead of its filename.
		if err := dec.Decode(dst); err != nil || strings.TrimSpace(*dst) == "" {
			return Settings{}, fmt.Errorf("slack: settings: %q: expected a nonempty string", key)
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return Settings{}, errors.New("slack: settings: invalid object ending")
	}
	if _, err := dec.Token(); err != io.EOF {
		return Settings{}, errors.New("slack: settings: unexpected trailing data")
	}
	for _, key := range []string{"bot_token_file", "app_token_file", "team_id", "bot_id"} {
		if !seen[key] {
			return Settings{}, fmt.Errorf("slack: settings: %q: missing field", key)
		}
	}
	for _, field := range []struct{ key, name string }{
		{"bot_token_file", s.BotTokenFile},
		{"app_token_file", s.AppTokenFile},
	} {
		if !plainTokenName(field.name) {
			return Settings{}, fmt.Errorf("slack: settings: %q: expected a plain file name inside the config directory", field.key)
		}
	}
	return s, nil
}

// Use a portable ASCII basename: letters, digits, dots, underscores and hyphens.
// Reject dot paths, trailing dots, separators, whitespace and device names, so
// names are never silently trimmed, cleaned or interpreted as another path.
func plainTokenName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}
