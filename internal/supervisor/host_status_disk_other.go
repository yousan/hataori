//go:build !linux && !darwin

package supervisor

import "errors"

func hostDiskAvailable(string) (uint64, error) {
	return 0, errors.New("disk source unavailable on this platform")
}
