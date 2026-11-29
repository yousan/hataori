package runner

import (
	"errors"

	"github.com/yousan/hataori/internal/machineio"
)

// readFollowedLines allows a newly advertised file to appear after the hook
// that names it. Until Source has identified it, a missing file at offset zero
// has no retained history to lose. Keep following it without blocking the hook
// (in particular, the readiness needed to deliver the first input).
func (r *Runner) readFollowedLines(lv *live, path string, off int64) ([][]byte, int64, readRange, error) {
	lines, end, proof, err := r.readLines(lv, path, off)
	var missing *machineio.ReadError
	if path != "" && off == 0 && errors.As(err, &missing) && missing.State == "missing" {
		// Check after readLines: Source may have succeeded and Read then lost
		// the file. openIO also loads durable bindings before this check.
		if _, bound := lv.sources[path]; !bound && lv.io != nil {
			return nil, off, readRange{}, nil
		}
	}
	return lines, end, proof, err
}
