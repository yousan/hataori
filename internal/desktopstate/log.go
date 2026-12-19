package desktopstate

import (
	"errors"
	"os"
	"sync"

	"github.com/yousan/hataori/internal/nativehttp"
)

// LogLimit bounds each desktop log file. Rotation keeps one previous
// generation, name.1, so one log never holds more than 2*LogLimit bytes.
const LogLimit = 1 << 20

// Log is a private, bounded diagnostics file under <root>/state/log. It holds
// only what the launcher and its daemon print; callers must not write tokens,
// login URLs or terminal content to it. Rotation replaces only name.1, the
// log's own previous generation; no other file is removed.
type Log struct {
	mu    sync.Mutex
	dir   *os.Root
	name  string
	limit int64
	f     *os.File
	size  int64
}

// OpenLog opens (creating privately) state/log and the named log in it.
func (s *State) OpenLog(name string) (*Log, error) {
	if err := RefuseCollision(s.state.Name(), "log"); err != nil {
		return nil, err
	}
	dir, err := nativehttp.OpenPrivateDir(s.state, "log", true)
	if err != nil {
		return nil, err
	}
	l, err := openLog(dir, name, LogLimit)
	if err != nil {
		dir.Close()
		return nil, err
	}
	return l, nil
}

func openLog(dir *os.Root, name string, limit int64) (*Log, error) {
	if limit < 1 {
		return nil, errors.New("desktop: log limit must be positive")
	}
	for _, n := range []string{name, name + ".1"} {
		if err := RefuseCollision(dir.Name(), n); err != nil {
			return nil, err
		}
	}
	f, err := nativehttp.OpenPrivateFile(dir, name, os.O_WRONLY|os.O_CREATE|os.O_APPEND)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Log{dir: dir, name: name, limit: limit, f: f, size: info.Size()}, nil
}

// Write never reports a failure: a full disk or a refused rotation must not
// stall a daemon whose output is being copied here. Output that cannot be
// stored is dropped. A single write longer than the limit keeps its tail.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(p)
	if int64(len(p)) > l.limit {
		p = p[int64(len(p))-l.limit:]
	}
	if l.f != nil && l.size+int64(len(p)) > l.limit {
		l.rotate()
	}
	if l.f == nil {
		return n, nil
	}
	written, _ := l.f.Write(p)
	l.size += int64(written)
	return n, nil
}

// rotate moves the current file to name.1 and starts an empty one. If that
// cannot be done safely, the current file is truncated instead, and if even
// that fails the log stops recording rather than grow past its bound.
func (l *Log) rotate() {
	l.f.Close()
	l.f = nil
	backup := l.name + ".1"
	if RefuseCollision(l.dir.Name(), backup) == nil {
		if info, err := l.dir.Lstat(backup); errors.Is(err, os.ErrNotExist) || err == nil && info.Mode().IsRegular() {
			if l.dir.Rename(l.name, backup) == nil {
				if f, err := nativehttp.OpenPrivateFile(l.dir, l.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND); err == nil {
					l.f, l.size = f, 0
					return
				}
			}
		}
	}
	f, err := nativehttp.OpenPrivateFile(l.dir, l.name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND)
	if err == nil {
		l.f, l.size = f, 0
	}
}

func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var err error
	if l.f != nil {
		err = l.f.Close()
		l.f = nil
	}
	return errors.Join(err, l.dir.Close())
}
