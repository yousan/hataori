package supervisor

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

const (
	attachmentNoticeMaxFiles = 10
	attachmentNoticeMaxBytes = 16 * 1024
)

// attachmentLiteralRenderer is injected by a future caller that owns the general
// trust/quoting policy. It must return a self-contained literal field block:
// every logical line and control/mention sequence must remain literal. The
// builder never interprets, trims or rewrites its result. This is a trusted
// dependency, not an identity callback supplied by an attachment's author.
type attachmentLiteralRenderer func(string) (string, error)

// buildAttachmentNotice is an unwired projection of already resolved outcomes.
// Path is the supplied agent-readable location, never discovered or normalized
// here. Exactly one of Path/Reason must be supplied; an empty name is literal.
// Every input is validated, even if limits omit it. The output contains a prefix
// of at most ten entries, followed by an explicit omitted count when necessary,
// and never exceeds 16 KiB. No field is truncated or split to fit the budget.
// All emitted names, paths and reasons pass through render, which alone owns
// safe literal presentation. A renderer failure returns no partial notice.
// This helper fetches nothing and grants no delivery or authority of its own.
func buildAttachmentNotice(files []control.InputFile, render attachmentLiteralRenderer) (string, error) {
	if render == nil {
		return "", errors.New("attachment notice: missing literal renderer")
	}
	for _, file := range files {
		if !utf8.ValidString(file.Name) || !utf8.ValidString(file.Path) || !utf8.ValidString(file.Reason) {
			return "", errors.New("attachment notice: invalid UTF-8 field")
		}
		if (file.Path == "") == (file.Reason == "") {
			return "", errors.New("attachment notice: exactly one outcome is required")
		}
	}
	if len(files) == 0 {
		return "", nil
	}
	omitted := func(count int) string {
		if count == 0 {
			return ""
		}
		return fmt.Sprintf("Attachments omitted: %d (notice limits).\n", count)
	}
	var entries []string
	for i, file := range files {
		if len(entries) == attachmentNoticeMaxFiles {
			break
		}
		name, err := render(file.Name)
		if err != nil {
			return "", errors.New("attachment notice: literal renderer refused name")
		}
		label, value := "Delivered location", file.Path
		if file.Reason != "" {
			label, value = "Skipped reason", file.Reason
		}
		outcome, err := render(value)
		if err != nil {
			return "", errors.New("attachment notice: literal renderer refused outcome")
		}
		if !utf8.ValidString(name) || !utf8.ValidString(outcome) {
			return "", errors.New("attachment notice: literal renderer returned invalid UTF-8")
		}
		// Bound individual rendered fields before combining them. The renderer
		// is responsible for its own resource limits while producing a field.
		if len(name) > attachmentNoticeMaxBytes || len(outcome) > attachmentNoticeMaxBytes {
			break
		}
		entry := fmt.Sprintf("Attachment %d\nName:\n%s\n%s:\n%s\n", i+1, name, label, outcome)
		if len(entry) > attachmentNoticeMaxBytes {
			break
		}
		entries = append(entries, entry)
	}
	// A remaining entry may be shorter than the omission notice it replaces.
	// Evaluate all bounded candidate prefixes before choosing the longest fit;
	// reserving a footer eagerly could omit even an entirely fitting input.
	shown, bytes := 0, 0
	for i, entry := range entries {
		bytes += len(entry)
		if bytes+len(omitted(len(files)-i-1)) <= attachmentNoticeMaxBytes {
			shown = i + 1
		}
	}
	var out strings.Builder
	for _, entry := range entries[:shown] {
		out.WriteString(entry)
	}
	out.WriteString(omitted(len(files) - shown))
	return out.String(), nil
}
