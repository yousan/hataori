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
// A zombie or dead task's permission-denied records are exempt whatever its
// command and owner.
// gone reports a process or thread whose procfs entry no longer exists or
// no longer reads; with last set, an exited process is ignored and an
// exited thread's group leader's entry decides instead.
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
	dir, stat, err := pinProc(filepath.Join(proc, rel))
	if procExited(err) {
		// A short-lived process or thread may exit after lsof reports it,
		// even after its entry is pinned. Ask for a new proof first. On the
		// last attempt, a process that has exited holds nothing, as long as
		// procfs itself is still there; for a thread, its thread group
		// leader's credentials decide under the same rules, and a leader
		// that has exited too means the whole process has.
		if !last {
			return false, "", true
		}
		if f.thread != "" {
			id = f.pid
			dir, stat, err = pinProc(filepath.Join(proc, f.pid))
		}
		if procExited(err) {
			st, err := os.Stat(proc)
			return err == nil && st.IsDir(), "", false
		}
	}
	if err != nil {
		return false, "", false
	}
	defer dir.Close()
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
	// A zombie or dead task has released its files, working directory and
	// mappings, whatever its command and owner: it uses nothing. The state
	// comes from the stat pinned above, with the command.
	//
	// A zombie thread group leader whose other threads live shows no files
	// even when readable. lsof may print no process-level record at all for
	// such a process, only its live threads' records; each is checked with
	// that thread's own state, never the leader's. Do not rely on the
	// leader's record being present. Only a thread whose entry is gone on
	// the last attempt is decided by the leader's stat: that thread has
	// exited and uses nothing itself, and the live threads are reported
	// and checked on their own.
	if state := strings.Fields(string(stat[end+2:])); len(state) > 0 && (state[0] == "Z" || state[0] == "X") {
		return true, command, false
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
		// Decide on the real, effective, saved and filesystem IDs, never on
		// proc directory ownership: Linux changes that ownership for
		// nondumpable processes. All four equal to this user is our own
		// process; all four different (a setuid-root helper of another
		// user, say) is another user's; a mix of both is neither.
		own := 0
		for _, field := range fields {
			n, err := strconv.ParseUint(field, 10, 32)
			if err != nil {
				return false, command, false
			}
			if n == uint64(uid) {
				own++
			}
		}
		if own == len(fields) {
			return slices.Contains(c.r.UnreadableIgnore, command), command, false
		}
		if own != 0 {
			return false, command, false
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

// pinProc opens a procfs entry and reads its stat through it. On error the
// entry is already closed.
func pinProc(path string) (*os.Root, []byte, error) {
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	stat, err := fs.ReadFile(dir.FS(), "stat")
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, stat, nil
}

// procExited reports an error that shows a procfs entry's process or thread
// has exited: its entry is gone, or, once pinned, its files say ESRCH.
func procExited(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}
