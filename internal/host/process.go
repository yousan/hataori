package host

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ProcessEnded reports whether the recorded host process ended, including
// an unreaped zombie or a reused PID. Unknown inspection is not proof of
// an end. It takes no lock and sends no signal to the process.
func ProcessEnded(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, HostPIDFile))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(b)))
	if err != nil || pid <= 1 {
		return false
	}
	identity, ended, err := processInfo(pid)
	if ended || errors.Is(err, syscall.ESRCH) {
		return true
	}
	if err != nil {
		return false
	}
	spec, _, err := ReadSpec(dir)
	if err != nil {
		return false
	}
	if spec.Process != "" {
		return validProcessIdentity(spec.Process) && identity != "" && identity != spec.Process
	}
	// Legacy hosts recorded only their PID. Start always appends dir as
	// the last argument. A different argv proves this is not that host;
	// matching or unreadable argv is only possible liveness, not ownership.
	args, err := processArgs(pid)
	return err == nil && len(args) > 0 && args[len(args)-1] != "" && args[len(args)-1] != dir
}

func validProcessIdentity(identity string) bool {
	f := strings.Split(identity, ":")
	if len(f) != 3 && len(f) != 4 || len(f[0]) != 36 {
		return false
	}
	boot, err := hex.DecodeString(strings.ReplaceAll(f[0], "-", ""))
	if err != nil || len(boot) != 16 {
		return false
	}
	pid, err := strconv.Atoi(f[1])
	if err != nil || pid <= 1 {
		return false
	}
	for _, value := range f[2:] {
		if _, err := strconv.ParseUint(value, 10, 64); err != nil {
			return false
		}
	}
	return true
}

// processArgsLimit bounds kernel argv inspection. A read reaching the limit
// is unknown: a prefix must never be mistaken for the complete arguments.
const processArgsLimit = 2 << 20

// splitArgs reads exactly argc NUL-terminated arguments, excluding any
// environment following them. argc < 0 reads the complete Linux cmdline.
func splitArgs(b []byte, argc int) ([]string, error) {
	var args []string
	for len(b) > 0 && argc != 0 {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			return nil, errors.New("host: incomplete process arguments")
		}
		args = append(args, string(b[:i]))
		b = b[i+1:]
		if argc > 0 {
			argc--
		}
	}
	if argc > 0 || len(args) == 0 {
		return nil, errors.New("host: incomplete process arguments")
	}
	return args, nil
}
