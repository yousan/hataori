//go:build !linux && !darwin

package host

import (
	"errors"
	"syscall"
)

func processInfo(pid int) (string, bool, error) {
	err := syscall.Kill(pid, 0)
	return "", errors.Is(err, syscall.ESRCH), err
}

func processArgs(int) ([]string, error) {
	return nil, errors.New("host: process arguments unavailable on this platform")
}
