package slack

import "github.com/yousan/hataori/internal/surface"

type uploadRefusal uint8

const (
	uploadInvalidLimits uploadRefusal = iota + 1
	uploadTooManyFiles
	uploadUnknownSize
	uploadFileTooLarge
)

// uploadLimitError contains only a policy condition, never source information.
type uploadLimitError struct{ Condition uploadRefusal }

func (e *uploadLimitError) Error() string {
	switch e.Condition {
	case uploadInvalidLimits:
		return "slack: invalid upload limits"
	case uploadTooManyFiles:
		return "slack: upload exceeds MaxFiles"
	case uploadUnknownSize:
		return "slack: upload requires known nonnegative file sizes"
	case uploadFileTooLarge:
		return "slack: upload exceeds MaxFileBytes"
	default:
		return "slack: upload refused"
	}
}

// preflightUpload checks normalized sizes without opening files or accessing a
// service. Negative sizes mean unknown and refuse even with no byte limit.
// MaxFiles == 0 allows only an empty batch; MaxFileBytes == 0 has the surface
// contract's no-limit meaning. Other surface limits do not affect files.
// Limits are per file, not aggregate: sizes are never added, so even multiple
// MaxInt64 sizes cannot wrap an accumulator. Success permits no delivery claim;
// integration must bound actual reads independently when sources can change.
func preflightUpload(sizes []int64, limits surface.Limits) error {
	if limits.MaxFiles < 0 || limits.MaxFileBytes < 0 {
		return &uploadLimitError{uploadInvalidLimits}
	}
	if len(sizes) > limits.MaxFiles {
		return &uploadLimitError{uploadTooManyFiles}
	}
	for _, size := range sizes {
		if size < 0 {
			return &uploadLimitError{uploadUnknownSize}
		}
		if limits.MaxFileBytes > 0 && size > limits.MaxFileBytes {
			return &uploadLimitError{uploadFileTooLarge}
		}
	}
	return nil
}
