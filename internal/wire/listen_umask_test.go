package wire

import (
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
)

// Listen must not change the process's umask, not even for a moment: a
// directory another goroutine makes meanwhile would lose its owner's
// search bit, and two overlapping calls could leave the umask set (#1665).
func TestListenLeavesTheUmaskAlone(t *testing.T) {
	umask := syscall.Umask(0o022) // read it: no other goroutine of this test runs yet
	syscall.Umask(umask)
	want := os.FileMode(0o700) &^ os.FileMode(umask)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	var wg sync.WaitGroup
	done := make(chan struct{})
	for i := 0; i < 2; i++ { // two instances, so the calls overlap
		root := t.TempDir()
		os.MkdirAll(filepath.Join(root, "state"), 0o700)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				srv, err := Listen(root, nil, log)
				if err != nil {
					t.Error(err)
					return
				}
				srv.Close()
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()

	dirs := t.TempDir()
	for n := 0; ; n++ {
		select {
		case <-done:
			if got := syscall.Umask(umask); got != umask {
				t.Fatalf("the umask is %03o after Listen, was %03o", got, umask)
			}
			return
		default:
		}
		d := filepath.Join(dirs, strconv.Itoa(n))
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			<-done
			t.Fatalf("a directory made while Listen ran has mode %03o, want %03o", st.Mode().Perm(), want)
		}
	}
}

// The socket is moved into place: Close removes it from there, once, so a
// second Close does not remove the socket of the daemon that listens next.
func TestCloseRemovesTheSocketOnce(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	first, err := Listen(root, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(first.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Type() != os.ModeSocket || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, want a socket with 0600", st.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(first.Path()), ".l*")); len(left) != 0 {
		t.Fatalf("Listen left %v behind", left)
	}
	first.Close()
	if _, err := os.Lstat(first.Path()); !os.IsNotExist(err) {
		t.Fatalf("the socket is still there after Close: %v", err)
	}
	second, err := Listen(root, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	first.Close()
	if _, err := os.Lstat(second.Path()); err != nil {
		t.Fatalf("a second Close of the first server removed the next one's socket: %v", err)
	}
	if c, err := net.Dial("unix", second.Path()); err != nil {
		t.Fatalf("connect after the first server closed twice: %v", err)
	} else {
		c.Close()
	}
}
