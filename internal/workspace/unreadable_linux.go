package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// unreadableProcess grants exceptions only to permission-denied procfs
// records. Other incomplete observations retain their existing refusal/retry.
// Readable files are always checked, even for an otherwise exempt process.
// gone reports a process or thread whose procfs entry no longer exists;
// with last set, an exited process is ignored and an exited thread's group
// leader's entry decides instead.
func (c *checker) unreadableProcess(f openFile, last bool) (ignore bool, command string, gone bool) {
	// Mirror pack pruning also uses processes(), without a workspace root.
	// Its immediate deletion has neither this boundary nor trash retention.
	if !filepath.IsAbs(c.root) || !within(c.top, filepath.Join(c.root, Dir)) {
		return false, "", false
	}
	canonical := func(s string) bool {
		n, err := strconv.ParseUint(s, 10, 32)
		return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
	}
	if !canonical(f.pid) || f.thread != "" && !canonical(f.thread) {
		return false, "", false
	}
	rel, id := f.pid, f.pid
	if f.thread != "" {
		rel, id = rel+"/task/"+f.thread, f.thread
	}
	proc := c.procRoot
	if proc == "" {
		proc = "/proc"
	}
	// Pin this proc entry: PID reuse must not combine different processes'
	// command and credentials. A process that exits makes the reads fail.
	dir, err := os.OpenRoot(filepath.Join(proc, rel))
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		// A short-lived process or thread may exit after lsof reports it.
		// Ask for a new proof first. On the last attempt, a process that has
		// exited holds nothing, as long as procfs itself is still there;
		// for a thread, its thread group leader's credentials decide under
		// the same rules.
		if !last {
			return false, "", true
		}
		if f.thread == "" {
			st, err := os.Stat(proc)
			return err == nil && st.IsDir(), "", false
		}
		id = f.pid
		dir, err = os.OpenRoot(filepath.Join(proc, f.pid))
	}
	if err != nil {
		return false, "", false
	}
	defer dir.Close()
	stat, err := fs.ReadFile(dir.FS(), "stat")
	if err != nil {
		return false, "", false
	}
	start, end := len(id)+2, strings.LastIndex(string(stat), ") ")
	if !strings.HasPrefix(string(stat), id+" (") || end < start {
		return false, "", false
	}
	command = string(stat[start:end])
	uid := os.Geteuid()
	if uid == 0 || os.Getuid() != uid {
		return false, command, false
	}
	// Match the exact proc path reported for this process/thread. Do not
	// apply the exception to missing files or an unfamiliar lsof failure.
	name := ""
	operation := "readlink"
	switch f.fd {
	case "cwd":
		name = "cwd"
	case "rtd":
		name = "root"
	case "txt":
		name = "exe"
	case "NOFD":
		name, operation = "fd", "opendir"
	default:
		// Unlike a PID or thread ID, descriptor 0 is valid.
		if f.fd == "0" || canonical(f.fd) {
			name = "fd/" + f.fd
		}
	}
	if name == "" || f.name != "/proc/"+rel+"/"+name+" ("+operation+": Permission denied)" {
		return false, command, false
	}
	status, err := fs.ReadFile(dir.FS(), "status")
	if err != nil {
		return false, command, false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "Uid:"))
		if len(fields) != 4 {
			return false, command, false
		}
		// Real, effective, saved and filesystem IDs must agree. In
		// particular, proc directory ownership is not the process UID:
		// Linux changes that ownership for nondumpable processes.
		owner, err := strconv.ParseUint(fields[0], 10, 32)
		if err != nil {
			return false, command, false
		}
		for _, field := range fields[1:] {
			n, err := strconv.ParseUint(field, 10, 32)
			if err != nil || n != owner {
				return false, command, false
			}
		}
		if owner == uint64(uid) {
			return slices.Contains(c.r.UnreadableIgnore, command), command, false
		}
		// The other-user exception depends on the instance boundary at
		// the time of this observation, never on a cached startup mode.
		st, err := os.Lstat(filepath.Join(c.root, Dir))
		if err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
			return false, command, false
		}
		return st.Sys().(*syscall.Stat_t).Uid == uint32(uid), command, false
	}
	return false, command, false
}
