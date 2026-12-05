package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EnvRun is the variable that marks every process of one start of a
// plugin: a random value, new at each start, that the plugin's children
// inherit. A process of an earlier run is told by it (leftovers).
const EnvRun = "HATAORI_PLUGIN_RUN"

// runRecord is what a start of a plugin leaves in
// state/plugin-run/<id>/run-<run>.json, written before the plugin starts
// and removed once its process group is killed: the value of EnvRun and
// the boot it runs in. A record found at the next start is of a daemon
// that died without stopping the plugin.
type runRecord struct {
	Run  string `json:"run"`
	Boot string `json:"boot"`
}

func (r *Runner) recordPath(g Grant, run string) string {
	return filepath.Join(r.State, "plugin-run", g.ID, "run-"+run+".json")
}

// The run's mark is a file next to its record, run-<run>.mark: empty, of
// mode 0, so that no process of this user can open it again. The start
// that made it hands it to the plugin as file descriptor 3, and what the
// plugin starts inherits it. A process that holds it open is of that run,
// also when its environment cannot be read: macOS 26 does not show another
// process's environment when it runs a system executable, as /bin/sh does.
// It is removed with the record, and while it exists its inode is no other
// file's.
func markPath(recPath string) string {
	return strings.TrimSuffix(recPath, ".json") + ".mark"
}

// fileID is a file's device and inode, and on Linux the mount it was
// found through.
type fileID struct{ dev, ino, mnt uint64 }

// markOf is the mark at path; the zero fileID when there is none, as for
// a run recorded before runs had a mark, or of a start that died before
// it made one. A mark that cannot be read is an error.
func markOf(path string) (fileID, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileID{}, nil
	}
	if err != nil {
		return fileID{}, err
	}
	id, ok := idOf(fi)
	if !fi.Mode().IsRegular() || !ok {
		return fileID{}, fmt.Errorf("the run's mark is not a regular file: %v", fi.Mode())
	}
	return mountOf(path, id)
}

// record writes rec, the record of a start of g, then makes its mark. It
// returns the mark, open, for the plugin to inherit. A record never lacks
// its mark once the plugin starts, and a mark never outlives its record:
// forget removes the mark first.
func (r *Runner) record(g Grant, rec runRecord) (*os.File, error) {
	path := r.recordPath(g, rec.Run)
	b, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	if err := writeNew(path, b, 0o600); err != nil {
		return nil, err
	}
	mark, err := os.OpenFile(markPath(path), os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return mark, nil
}

// forget removes the run's mark, then the record at path.
func forget(path string) {
	os.Remove(markPath(path))
	os.Remove(path)
}

// leftovers kills what earlier runs of g left, when the daemon died
// without stopping it, before g starts again. A process is of an earlier
// run when it runs as this OS user, on the boot the run recorded, and its
// environment holds that run's EnvRun, a random value no other process
// has unless it inherited it from that run, or it holds that run's mark
// open (markPath), which only that run handed out. Nothing else is signalled,
// whatever its process group or pid. On Linux the process is held by a
// pidfd from before the check until the signal; on macOS its start time is
// read again just before the signal. A record is removed once its run's
// processes were all looked for; one that could not be, or whose look ctx
// ended, is kept and tried again at the next start.
func (r *Runner) leftovers(ctx context.Context, g Grant) {
	paths, _ := filepath.Glob(filepath.Join(r.State, "plugin-run", g.ID, "run-*.json"))
	if len(paths) == 0 {
		return
	}
	boot, err := bootID()
	if err != nil {
		r.Log.Warn("plugin: this boot's id cannot be read; what earlier runs left is not looked for", "plugin", g.ID, "err", err)
		return
	}
	for _, path := range paths {
		var rec runRecord
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &rec) != nil || len(rec.Run) != 32 || strings.Trim(rec.Run, "0123456789abcdef") != "" ||
			filepath.Base(path) != "run-"+rec.Run+".json" {
			r.Log.Warn("plugin: an earlier run's record cannot be read; nothing of it is signalled", "plugin", g.ID, "record", filepath.Base(path))
			forget(path)
			continue
		}
		if rec.Boot != boot {
			forget(path) // another boot: nothing of that run runs
			continue
		}
		killed, done := r.sweep(ctx, g, rec.Run)
		if killed > 0 {
			r.Log.Warn("plugin: killed what an earlier run left", "plugin", g.ID, "processes", killed)
		}
		if done {
			forget(path)
		}
	}
}

// sweep kills every process of this user whose environment holds run's
// EnvRun, or that holds run's mark open, the daemon's own aside. It looks again after a pass that killed
// some, so that what one forked meanwhile is found too, up to a few
// passes. It returns how many it killed, and whether every process was
// looked for: not when the processes could not be listed, one could not
// be checked or killed, or ctx ended.
func (r *Runner) sweep(ctx context.Context, g Grant, run string) (int, bool) {
	list := ownProcesses
	if r.processes != nil {
		list = r.processes
	}
	marker := EnvRun + "=" + run
	mark, err := markOf(markPath(r.recordPath(g, run))) // none: by the environment only
	if err != nil {
		r.Log.Warn("plugin: a run's mark cannot be read; what it left is looked for at the next start", "plugin", g.ID, "err", err)
		return 0, false
	}
	total := 0
	for pass := 0; pass < 5; pass++ {
		pids, err := list()
		if err != nil {
			r.Log.Warn("plugin: processes cannot be listed; what a run left is looked for at the next start", "plugin", g.ID, "err", err)
			return total, false
		}
		killed, failed := 0, 0
		for _, pid := range pids {
			if ctx.Err() != nil {
				return total + killed, false
			}
			if pid == os.Getpid() {
				continue
			}
			ok, err := killIfOfRun(pid, marker, mark)
			if err != nil {
				failed++
				r.Log.Warn("plugin: a process could not be checked or killed", "plugin", g.ID, "pid", pid, "err", err)
			} else if ok {
				killed++
			}
		}
		total += killed
		if failed > 0 {
			return total, false
		}
		if killed == 0 {
			return total, true
		}
	}
	return total, false // still more, after the last pass: tried again at the next start
}

// hasEnv reports whether the NUL-separated list env holds the entry kv.
func hasEnv(env []byte, kv string) bool {
	for len(env) > 0 {
		i := 0
		for i < len(env) && env[i] != 0 {
			i++
		}
		if string(env[:i]) == kv {
			return true
		}
		if i == len(env) {
			break
		}
		env = env[i+1:]
	}
	return false
}
