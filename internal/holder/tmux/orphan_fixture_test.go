package tmux

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A registration is a lifetime channel, not authority to signal a numeric PID.
// The child waits for acknowledgement while its pane parent is still alive.
// Once registered it exits on channel loss even after reparenting to launchd.
type fixtureRegistration struct {
	Process fixtureProcess
	Conn    net.Conn
}

func closeFixtureRegistrations(registrations []fixtureRegistration) {
	for _, r := range registrations {
		r.Conn.Close()
	}
}

func fixtureDescendant(p fixtureProcess, roots []*os.Process) bool {
	if !p.matches() {
		return false
	}
	ms, err := processes(context.Background())
	if err != nil {
		return false
	}
	parent := map[int]int{}
	for _, m := range ms {
		parent[m.pid] = m.parent
	}
	pid := p.PID
	for depth := 0; pid > 1 && depth < 64; depth++ {
		for _, root := range roots {
			if parent[pid] == root.Pid {
				return p.matches()
			}
		}
		pid = parent[pid]
	}
	return false
}

func registerFixtureProcess(owner string) (net.Conn, error) {
	p, ok := fixtureIdentity(os.Getpid())
	if !ok {
		return nil, errors.New("unknown fixture helper identity")
	}
	conn, err := net.DialTimeout("unix", owner, 5*time.Second)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err = json.NewEncoder(conn).Encode(fixtureRequest{Register: &p}); err != nil {
		conn.Close()
		return nil, err
	}
	var reply fixtureReply
	if err = json.NewDecoder(conn).Decode(&reply); err != nil {
		conn.Close()
		return nil, err
	}
	if reply.Code != 0 {
		conn.Close()
		return nil, errors.New(string(reply.Stderr))
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

type fixtureSleepSpec struct {
	Owner, Ready, Gate string
	CloseTerminal      bool
}

func fixtureSleepMain(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var spec fixtureSleepSpec
	if err = json.Unmarshal(b, &spec); err != nil {
		return err
	}
	conn, err := registerFixtureProcess(spec.Owner)
	if err != nil {
		return err
	}
	defer conn.Close()
	// HUP is ignored by the original orphan-producing shell fixture as well.
	ignoreFixtureHUP()
	ended := make(chan struct{})
	go func() { io.Copy(io.Discard, conn); close(ended) }()
	if spec.Ready != "" {
		ready := filepath.Join(spec.Ready, strconv.Itoa(os.Getpid()))
		if override := os.Getenv("HATAORI_TMUX_HELPER_READY"); override != "" {
			relative, e := filepath.Rel(spec.Ready, override)
			if e != nil || !filepath.IsLocal(relative) {
				return errors.New("readiness path escaped fixture")
			}
			ready = override
		}
		if err = writePrivate(ready, []byte("registered")); err != nil {
			return err
		}
	}
	for spec.Gate != "" {
		if _, err = os.Stat(spec.Gate); err == nil {
			break
		}
		select {
		case <-ended:
			return nil
		case <-time.After(10 * time.Millisecond):
		}
	}
	if spec.CloseTerminal {
		if err = closeFixtureTerminal(); err != nil {
			return err
		}
	}
	select {
	case <-ended:
		return nil
	case <-time.After(10 * time.Minute):
		return nil
	}
}

func (s *server) sleeperCommand(spec fixtureSleepSpec) (string, string) {
	s.t.Helper()
	dir, err := os.MkdirTemp(s.dir, "registered-")
	if err != nil {
		s.t.Fatal(err)
	}
	spec.Owner = filepath.Join(s.dir, "owner")
	spec.Ready = dir
	b, err := json.Marshal(spec)
	if err != nil {
		s.t.Fatal(err)
	}
	config := filepath.Join(dir, "spec.json")
	if err = os.WriteFile(config, b, 0o600); err != nil {
		s.t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		s.t.Fatal(err)
	}
	return quote(self) + " fixture-sleep " + quote(config), dir
}

func (s *server) orphanScript(child string) string {
	command, ready := s.sleeperCommand(fixtureSleepSpec{})
	return "trap '' HUP; ready=$(mktemp -d " + quote(filepath.Join(ready, "launch.XXXXXX")) + ") || exit 1; " +
		"HATAORI_TMUX_HELPER_READY=\"$ready/registered\" " + command + " & owned=$!; echo $owned >> " + quote(child) + "; " +
		"until [ -s \"$ready/registered\" ]; do sleep 0.01; done; sleep 0.3; exit 3"
}

func (s *server) ownedClosingProgram(program string) string {
	original := strings.Replace(closes, "kept", filepath.Join(s.dir, "kept"), 1)
	if !strings.HasPrefix(program, original) {
		return program
	}
	command, _ := s.sleeperCommand(fixtureSleepSpec{Gate: filepath.Join(s.dir, "kept"), CloseTerminal: true})
	return "exec " + command + strings.TrimPrefix(program, original)
}

// These operations remain test-only and keep the fixture PID/group unchanged.

func ignoreFixtureHUP() { signal.Ignore(syscall.SIGHUP) }
func closeFixtureTerminal() error {
	f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, fd := range []int{0, 1, 2} {
		if err = unix.Dup2(int(f.Fd()), fd); err != nil {
			return err
		}
	}
	return nil
}

func TestFixtureEndedDistinguishesReplacementFromUnknown(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	p, ok := fixtureIdentity(cmd.Process.Pid)
	if !ok {
		t.Fatal("sentinel identity is unavailable")
	}
	old := p
	old.Start = old.Start.Add(-time.Minute)
	if ended, err := fixtureEnded(old); err != nil || !ended {
		t.Fatalf("known replacement must prove original ended: %v %v", ended, err)
	}
	if ended, err := fixtureEnded(fixtureProcess{PID: p.PID}); err == nil || ended {
		t.Fatalf("unknown identity accepted: %v %v", ended, err)
	}
	if ended, err := fixtureEnded(p); err != nil || ended {
		t.Fatalf("live sentinel misclassified: %v %v", ended, err)
	}
}
