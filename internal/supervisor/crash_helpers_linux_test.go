package supervisor

import (
	"bytes"
	"fmt"
	"os"
	"strings"
)

// Use the kernel start tick directly: proctest.Start estimates a wall-clock
// time on Linux, so successive reads are not exactly equal.
func crashProcessStart(pid int) (string, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", false
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return "", false
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return "", false
	}
	return fields[19], true
}
