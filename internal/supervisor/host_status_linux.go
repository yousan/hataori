//go:build linux

package supervisor

import (
	"fmt"
	"io"
	"os"
	"runtime"
)

func platformHostStatus() hostStatusSource {
	return hostStatusSource{readFile: func(path string) ([]byte, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 65537))
		if err == nil && len(b) > 65536 {
			err = fmt.Errorf("host source exceeds 64 KiB")
		}
		return b, err
	}, disk: hostDiskAvailable, cpus: runtime.NumCPU}
}
