// Package desktopmanifest parses the format-1 desktop release manifest.
// Parsing establishes no signature, provenance, compatibility with the running
// instance, or permission to execute. Callers must verify those independently.
package desktopmanifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"
)

// MaxBytes includes all whitespace, including whitespace after the object.
const MaxBytes = 16384

// Manifest is an application-owned release record, independent of host OS.
// No field or digest is normalized during decoding.
type Manifest struct {
	Format          int               `json:"format"`
	Version         string            `json:"version"`
	Commit          string            `json:"commit"`
	Platform        string            `json:"platform"`
	Arch            string            `json:"arch"`
	Schema          int64             `json:"schema"`
	ControlProtocol string            `json:"control_protocol"`
	HostCapability  string            `json:"host_capability"`
	Files           map[string]string `json:"files"`
}

var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-dev\.[0-9a-f]{40})?$`)
var commit = regexp.MustCompile(`^[0-9a-f]{40}$`)
var protocol = regexp.MustCompile(`^[1-9][0-9]*\.[0-9]+$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var invalid = errors.New("desktopmanifest: invalid format-1 manifest")

// object requires each exact field once. Escaped keys are compared after JSON
// decoding, so alternate spellings cannot hide duplicates. Case variants and
// unknown keys are rejected rather than matched using struct decoding's rules.
func object(data []byte, fields ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	allowed := make(map[string]bool, len(fields))
	for _, field := range fields {
		allowed[field] = true
	}
	values := make(map[string]json.RawMessage, len(fields))
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, invalid
		}
		key, ok := token.(string)
		if !ok || !allowed[key] {
			return nil, invalid
		}
		if _, exists := values[key]; exists {
			return nil, invalid
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, invalid
		}
		values[key] = value
	}
	if token, err = d.Token(); err != nil || token != json.Delim('}') {
		return nil, invalid
	}
	if _, err = d.Token(); err != io.EOF || len(values) != len(fields) {
		return nil, invalid
	}
	return values, nil
}

// Decode reads at most MaxBytes+1 bytes. Every error returns the zero value,
// never a partially usable identity. It validates syntax/shape only; in
// particular it does not compare release protocols or schemas with this build.
func Decode(reader io.Reader) (Manifest, error) {
	if reader == nil {
		return Manifest{}, invalid
	}
	data, err := io.ReadAll(io.LimitReader(reader, MaxBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(data) > MaxBytes || !utf8.Valid(data) {
		return Manifest{}, invalid
	}
	fields, err := object(data, "format", "version", "commit", "platform", "arch", "schema", "control_protocol", "host_capability", "files")
	if err != nil {
		return Manifest{}, err
	}
	if _, err := object(fields["files"], "hataori", "hataori-desktop-transport"); err != nil {
		return Manifest{}, err
	}
	// encoding/json accepts null into scalar types; explicitly reject it even
	// when the target's zero value would fail validation below.
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return Manifest{}, invalid
		}
	}
	var result Manifest
	if err := json.Unmarshal(data, &result); err != nil {
		return Manifest{}, invalid
	}
	if result.Format != 1 || !version.MatchString(result.Version) || !commit.MatchString(result.Commit) ||
		(result.Platform != "darwin" && result.Platform != "linux") || (result.Arch != "arm64" && result.Arch != "x64") ||
		result.Schema < 1 || result.Schema > 9007199254740991 || !protocol.MatchString(result.ControlProtocol) ||
		result.HostCapability != "input-batch-v1" {
		return Manifest{}, invalid
	}
	for _, value := range result.Files {
		if !digest.MatchString(value) {
			return Manifest{}, invalid
		}
	}
	return result, nil
}
