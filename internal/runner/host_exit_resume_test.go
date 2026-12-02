package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/host"
)

func TestLiveHostPIDFileTimesDoNotProveExit(t *testing.T) {
	f := newFixture(t, options{})
	f.start("reply first")
	waitFor(t, "the first turn", 15*time.Second, f.has("turn_ended", 1))
	dir := StateDir(f.root, 1)
	path := filepath.Join(dir, host.HostPIDFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chtimes(path, info.ModTime(), info.ModTime())
	for _, when := range []time.Time{time.Unix(1, 0), time.Now().Add(time.Hour)} {
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		if got := f.run.alive(dir); got.State != holder.Running {
			t.Fatalf("live host after PID-file time change: %+v", got)
		}
	}
	send(t, owner(f.core), thread, "m2", "reply second")
	waitFor(t, "another turn on the same host", 15*time.Second, f.has("turn_ended", 2))
	if ready := readyLines(t, f.root, 1); len(ready) != 1 {
		t.Fatalf("the live host was replaced: %v", ready)
	}
}

// A turn-limit exit ends only the host, not the daemon or the conversation.
// The next input to the same thread must resume it, even if stale records
// now name an unrelated live process and leave a socket path behind.
func TestSameThreadResumesAfterHostSelfExit(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "normal-exit"
		if stale {
			name = "reused-pid-and-stale-socket"
		}
		t.Run(name, func(t *testing.T) {
			forms(t, func(t *testing.T, terminal bool) {
				f := newFixture(t, options{terminal: terminal})
				f.run.endWait = 500 * time.Millisecond
				f.start("fail limit\nexit-after-turn")
				waitFor(t, "the turn-limit end", 15*time.Second, f.has("turn_ended", 1))
				ends := f.eventData("turn_ended")
				if len(ends) != 1 || ends[0]["reason"] != "limit" {
					t.Fatalf("turn ends: %v", ends)
				}
				dir := StateDir(f.root, 1)
				var pid int
				var conversation string
				if err := f.st.DB.QueryRow(`SELECT host_pid, agent_session_id FROM sessions WHERE id=1`).Scan(&pid, &conversation); err != nil {
					t.Fatal(err)
				}
				if pid <= 1 || conversation == "" {
					t.Fatalf("host PID %d, conversation %q", pid, conversation)
				}
				// Collect a zombie left by the negative control only after
				// all assertions. Wait for this child alone.
				t.Cleanup(func() { _, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil) })
				waitFor(t, "the host's self-exit", 15*time.Second, func() bool {
					return host.Gone(dir) && sessionState(t, f.st, 1) == "asleep"
				})
				if st, ok, err := host.ReadStatus(dir); err != nil || !ok || !st.Exited || st.Stopped || st.Code != 0 {
					t.Fatalf("host did not exit on its own: %+v, %v, %v", st, ok, err)
				}
				if stale {
					path := filepath.Join(dir, host.HostPIDFile)
					if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
						t.Fatal(err)
					}
					old := time.Unix(1, 0)
					if err := os.Chtimes(path, old, old); err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Dir(host.SocketPath(dir)), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(host.SocketPath(dir), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				send(t, owner(f.core), thread, "m2", "reply resumed")
				waitFor(t, "the same thread's resumed turn", 15*time.Second, f.has("turn_ended", 2))
				ready := readyLines(t, f.root, 1)
				if len(ready) != 2 || ready[1]["resume"] != conversation || ready[1]["session"] != conversation {
					t.Fatalf("start-up reports %v; want resume of %s", ready, conversation)
				}
				texts := f.eventData("text")
				if len(texts) == 0 || texts[len(texts)-1]["text"] != "resumed" || count(t, f.st, "sessions") != 1 {
					t.Fatalf("same-thread resume: texts %v, sessions %d", texts, count(t, f.st, "sessions"))
				}
				waitFor(t, "the original host to be reaped without restarting the daemon", 10*time.Second, func() bool {
					return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
				})
			})
		})
	}
}
