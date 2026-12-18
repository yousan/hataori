package hostterm

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The monitor finds a fixture's server by the pid the kernel gives for a
// socket's peer, and tells a process from a later one with its pid by its
// start. Both read the kernel differently on Linux and macOS.
func TestFixtureProcessIdentity(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "hhs") // short enough for macOS sockets
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if pid, ok := peerPID(sock); !ok || pid != os.Getpid() {
		t.Fatalf("the peer of a socket this process listens on: %d %v, not %d", pid, ok, os.Getpid())
	}
	if _, ok := peerPID(filepath.Join(dir, "absent")); ok {
		t.Fatal("an absent socket has a peer")
	}

	cmd := exec.Command("sleep", "600")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	p, ok := fixtureIdentity(cmd.Process.Pid)
	if !ok {
		t.Fatalf("process %d: no start", cmd.Process.Pid)
	}
	if again, _ := fixtureIdentity(p.PID); again != p || !p.matches() {
		t.Fatalf("process %d: start %d, then %d", p.PID, p.Start, again.Start)
	}
	if ended, err := p.ended(); err != nil || ended {
		t.Fatalf("a running process ended: %v %v", ended, err)
	}
	if other := (fixtureProcess{p.PID, p.Start - 1}); other.matches() {
		t.Fatal("a process with another start matches")
	}
	cmd.Process.Kill()
	cmd.Wait()
	if ended, err := p.ended(); err != nil || !ended || p.matches() {
		t.Fatalf("a reaped process: ended %v %v, matches %v", ended, err, p.matches())
	}
}
