package tmux

import (
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Older tmux compatibility tests run on Linux. Retain ownership when its
// server daemonizes, so no adopted server PID can be reused before cleanup.
func ownFixtureDaemons() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// Read the monitor's children without starting ps (which could itself be
// reaped between a snapshot and inspection). No child waits run concurrently.
func adoptedFixtureServers() ([]*os.Process, error) {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var out []*os.Process
	for _, task := range tasks {
		b, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "children"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		for _, field := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(field)
			if err != nil {
				return out, err
			}
			if pid <= 1 || seen[pid] {
				continue
			}
			seen[pid] = true
			p, err := os.FindProcess(pid)
			if err != nil {
				return out, err
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// Old display-message requires a pane, so it cannot identify an empty
// bootstrap server. The private socket's kernel peer credentials work before
// the first session and are subsequently checked against our adopted children.
func legacyFixtureServerPID(sock string) (int, bool) {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		return 0, false
	}
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var pid int
	var credErr error
	if err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		credErr = e
		if e == nil {
			pid = int(cred.Pid)
		}
	}); err != nil {
		return 0, false
	}
	return pid, credErr == nil && pid > 1
}

func TestFixtureSocketPeerIdentity(t *testing.T) {
	dir, err := os.MkdirTemp("", "hx-peer")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if pid, ok := legacyFixtureServerPID(sock); !ok || pid != os.Getpid() {
		t.Fatalf("socket peer identity: %d %v", pid, ok)
	}
	if _, ok := legacyFixtureServerPID(filepath.Join(dir, "absent")); ok {
		t.Fatal("absent private socket has a peer")
	}
}
