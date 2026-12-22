//go:build !linux

package supervisor

import (
	"errors"
	"runtime"
)

func platformHostStatus() hostStatusSource {
	return hostStatusSource{
		readFile: func(string) ([]byte, error) { return nil, errors.New("host source unavailable on this platform") },
		disk:     hostDiskAvailable, cpus: runtime.NumCPU,
	}
}
