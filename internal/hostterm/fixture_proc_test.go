package hostterm

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

// listenEnv has the test binary, run again with TestFixtureProcessIdentity,
// listen on the Unix socket it names until its standard input ends.
const listenEnv = "HATAORI_HOSTTERM_LISTEN"

// The monitor finds a fixture's server by the pid the kernel gives for a
// socket's peer, and tells a process from a later one with its pid by its
// start. Both read the kernel differently on Linux and macOS.
func TestFixtureProcessIdentity(t *testing.T) {
	if sock := os.Getenv(listenEnv); sock != "" {
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		os.Stdout.WriteString("listening\n")
		io.Copy(io.Discard, os.Stdin)
		return
	}
	dir, err := os.MkdirTemp("/tmp", "hhs") // short enough for macOS sockets
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Another process listens, so that its pid is not this one's, which
	// is the dialing side's.
	server := exec.Command(self, "-test.run=^TestFixtureProcessIdentity$")
	server.Env = append(os.Environ(), listenEnv+"="+sock)
	stdin, err := server.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	server.Stderr = os.Stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); server.Process.Kill(); server.Wait() })
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "listening\n" {
		t.Fatalf("the listener said %q", line)
	}
	want, ok := fixtureIdentity(server.Process.Pid)
	if !ok {
		t.Fatalf("process %d: no start", server.Process.Pid)
	}
	if got, ok := socketServer(sock); !ok || got != want {
		t.Fatalf("the server of a socket process %d listens on: %+v %v, not %+v", want.PID, got, ok, want)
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
	// Not reaped yet: a zombie, the same process, ended.
	for deadline := time.Now().Add(10 * time.Second); !proctest.Ended(p.PID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("killed process %d is not a zombie", p.PID)
		}
	}
	if ended, err := p.ended(); err != nil || !ended || !p.matches() {
		t.Fatalf("a zombie: ended %v %v, matches %v", ended, err, p.matches())
	}
	cmd.Wait()
	if ended, err := p.ended(); err != nil || !ended || p.matches() {
		t.Fatalf("a reaped process: ended %v %v, matches %v", ended, err, p.matches())
	}
}
