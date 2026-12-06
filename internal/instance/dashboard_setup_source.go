package instance

import (
	"errors"
	"io"
	"os"
)

// ReadDashboardSource reads only this instance's private regular config. It
// returns no secret-bearing error and never opens a path outside the root.
func ReadDashboardSource(root *os.Root) ([]byte, error) {
	f, err := root.Open(ConfigFile)
	if err != nil {
		return nil, errors.New("dashboard setup: source configuration unavailable")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("dashboard setup: source configuration must be a private regular file")
	}
	const limit = 16 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return nil, errors.New("dashboard setup: source configuration unavailable or too large")
	}
	return b, nil
}
