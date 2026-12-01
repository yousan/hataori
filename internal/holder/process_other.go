//go:build !linux && !darwin

package holder

import (
	"errors"
	"syscall"
	"time"
)

func processEnded(pid int, _ time.Time) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
