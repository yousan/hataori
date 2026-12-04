package host

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ProcessEnded reports whether the recorded host process ended, including
// an unreaped zombie or a PID now belonging to an unrelated process. Unknown
// inspection retains possible liveness. It takes no lock and sends no signal.
func ProcessEnded(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, HostPIDFile))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(b)))
	if err != nil || pid <= 1 {
		return false
	}
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	// An accepting Unix socket may belong to a live host of this directory.
	// Send no request. This also avoids spawning ps on ordinary live polls.
	if c, err := net.DialTimeout("unix", SocketPath(dir), 100*time.Millisecond); err == nil {
		c.Close()
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, err = exec.CommandContext(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "pid=", "-o", "stat=", "-o", "args=").Output()
	if err != nil {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	return processEnded(b, pid, dir)
}

// processEnded reads one complete, headerless ps row. Start appends the
// state directory as the host's final argument; a different command cannot
// be that host. Matching arguments establish only possible liveness, never
// ownership or permission to signal. No timestamp is an identity proof.
func processEnded(b []byte, pid int, dir string) bool {
	if !bytes.HasSuffix(b, []byte("\n")) {
		return false
	}
	line := strings.TrimSuffix(string(b), "\n")
	if strings.ContainsAny(line, "\r\n") {
		return false
	}
	field := func() string {
		line = strings.TrimLeft(line, " \t")
		i := strings.IndexAny(line, " \t")
		if i < 0 {
			f := line
			line = ""
			return f
		}
		f := line[:i]
		line = line[i:]
		return f
	}
	got, err := strconv.Atoi(field())
	if err != nil || got != pid {
		return false
	}
	stat := field()
	if stat == "" || !strings.ContainsRune("RSDTtWZXIUE", rune(stat[0])) {
		return false
	}
	if stat[0] == 'Z' || stat[0] == 'X' {
		return true
	}
	args := strings.TrimLeft(line, " \t")
	if args == "" {
		return false
	}
	// ps substitutes a bracketed/parenthesized executable name when argv
	// is unavailable. Display width does not make that an argv inspection.
	if strings.HasPrefix(args, "[") && strings.HasSuffix(args, "]") ||
		strings.HasPrefix(args, "(") && strings.HasSuffix(args, ")") {
		return false
	}
	// ps may quote or escape unusual path bytes differently across OSes.
	// Such a rendering cannot prove a mismatch. Normal absolute state paths
	// contain only these bytes, and -ww disables display-width truncation.
	if dir == "" || strings.IndexFunc(dir, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-", r))
	}) >= 0 {
		return false
	}
	return args != dir && !strings.HasSuffix(args, " "+dir)
}
