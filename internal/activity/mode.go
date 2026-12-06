package activity

import "fmt"

// Mode selects publication of user-visible activity, independently of its source.
type Mode string

const (
	Streaming Mode = "streaming"
	FinalOnly Mode = "final-only"
	Off       Mode = "off"
)

// ResolveMode applies one policy level. Rejecting two settings at the same
// level keeps old boolean configurations unambiguous during migration.
func ResolveMode(mode *string, legacy *bool, inherited Mode) (Mode, error) {
	if mode != nil && legacy != nil {
		return "", fmt.Errorf("progress_log_mode and progress_logs cannot both be set at the same level")
	}
	if mode != nil {
		m := Mode(*mode)
		if m != Streaming && m != FinalOnly && m != Off {
			return "", fmt.Errorf("progress_log_mode must be streaming, final-only or off")
		}
		return m, nil
	}
	if legacy != nil {
		if !*legacy {
			return Off, nil
		}
		return FinalOnly, nil
	}
	if inherited == "" {
		return FinalOnly, nil
	}
	return inherited, nil
}
