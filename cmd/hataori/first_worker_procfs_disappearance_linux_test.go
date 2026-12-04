package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestFirstWorkerProcfsDisappearance(t *testing.T) {
	// EOF ends only this directly created child; no PID lookup or signal is
	// needed. Retaining its proc inode makes ESRCH deterministic after Wait.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close(); writer.Close() })
	cmd := exec.Command("/bin/cat")
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = reader
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	joined := false
	t.Cleanup(func() {
		writer.Close()
		if !joined {
			if err := cmd.Wait(); err != nil {
				t.Error(err)
			}
		}
	})
	reader.Close()
	pid := cmd.Process.Pid
	stat, err := os.Open("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stat.Close() })
	root := t.TempDir()
	entry := filepath.Join(root, strconv.Itoa(pid))
	if err := os.Mkdir(entry, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(entry, "stat")
	if err := os.Symlink("/proc/self/fd/"+strconv.FormatUint(uint64(stat.Fd()), 10), path); err != nil {
		t.Fatal(err)
	}
	birth, ended, err := firstWorkerBirthIn(root, pid)
	if err != nil || ended || birth == "" {
		t.Fatalf("live owned birth unavailable: %q %t %v", birth, ended, err)
	}
	actual, actualEnded, err := firstWorkerBirth(pid)
	if err != nil || actualEnded || actual != birth {
		t.Fatalf("private view changed the live birth: %q %t %v", actual, actualEnded, err)
	}
	children, err := firstWorkerChildrenIn(root, os.Getpid())
	if err != nil || len(children) != 1 || children[0] != pid {
		t.Fatalf("private fallback lost the live owned child: %v %v", children, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	joined = true
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("held owned proc inode did not demonstrate ESRCH: %v", err)
	}
	t.Run("birth", func(t *testing.T) {
		birth, ended, err := firstWorkerBirthIn(root, pid)
		if err != nil || !ended || birth != "" {
			t.Fatalf("disappeared owned birth was not ended: %q %t %v", birth, ended, err)
		}
	})
	t.Run("fallback", func(t *testing.T) {
		children, err := firstWorkerChildrenIn(root, os.Getpid())
		if err != nil || len(children) != 0 {
			t.Fatalf("disappeared owned fallback candidate was not ignored: %v %v", children, err)
		}
	})
}

func TestFirstWorkerProcfsMetadataRefusals(t *testing.T) {
	// Capture only this test process's kernel metadata. Malformed input is a
	// truncated copy of it, never a stat record invented from memory.
	captured, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	end := bytes.LastIndexByte(captured, ')')
	if end < 0 {
		t.Fatal("own stat has no command terminator")
	}
	for _, kind := range []string{"missing", "malformed", "directory"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			pid := os.Getpid()
			entry := filepath.Join(root, strconv.Itoa(pid))
			if err := os.Mkdir(entry, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(entry, "stat")
			switch kind {
			case "malformed":
				err = os.WriteFile(path, captured[:end+1], 0600)
			case "directory":
				err = os.Mkdir(path, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			birth, ended, birthErr := firstWorkerBirthIn(root, pid)
			children, scanErr := firstWorkerScanChildren(root, os.Getpid())
			if kind == "missing" {
				if birth != "" || !ended || birthErr != nil || len(children) != 0 || scanErr != nil {
					t.Fatalf("nonexistence changed: %q %t %v %v %v", birth, ended, birthErr, children, scanErr)
				}
				return
			}
			if birth != "" || ended || birthErr == nil || scanErr == nil {
				t.Fatalf("untrusted metadata accepted: %q %t %v %v %v", birth, ended, birthErr, children, scanErr)
			}
		})
	}
}

func TestFirstWorkerProcfsErrorClassification(t *testing.T) {
	// Inject OS failures, not process metadata. File modes cannot establish
	// EACCES for a runner with DAC override capability (including some CI).
	for _, errno := range []syscall.Errno{syscall.ENOENT, syscall.ESRCH, syscall.EACCES, syscall.EPERM, syscall.EIO} {
		err := &os.PathError{Op: "read", Path: "stat", Err: errno}
		want := errno == syscall.ENOENT || errno == syscall.ESRCH
		if got := firstWorkerProcDisappeared(err); got != want {
			t.Errorf("classification of %v: got %t, want %t", errno, got, want)
		}
	}
	if firstWorkerProcDisappeared(nil) {
		t.Fatal("successful observation classified as disappeared")
	}
}
