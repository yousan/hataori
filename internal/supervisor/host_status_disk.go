//go:build linux || darwin

package supervisor

import (
	"math"

	"golang.org/x/sys/unix"
)

func hostDiskBytes(available uint64, size int64) (uint64, error) {
	if size <= 0 || available > math.MaxUint64/uint64(size) {
		return 0, unix.EOVERFLOW
	}
	// Bavail excludes blocks reserved for privileged users.
	return available * uint64(size), nil
}
