package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"
)

// HARNESS EVIDENCE ONLY. This is deliberately not a Claude dialog and must
// never be copied into parser testdata as an observed screen.
const noKeyHarnessOutput = "\x1b[2J\x1b[3;7H\x1b[1;31mHARNESS EVIDENCE ONLY\x1b[0m\x1b[6n"

type noKeyChildReport struct {
	Dir     string
	Env     []string
	PID     int
	Session int
}

func TestNoKeyCaptureChild(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-2] != "--no-key-harness" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	if mode == "sibling" {
		for {
			time.Sleep(time.Second)
		}
	}
	// Raw mode lets the harness detect even a lone escape, CR, or terminal
	// query reply, rather than hiding it in the terminal's canonical buffer.
	if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	dir, err := os.Getwd()
	if err != nil {
		os.Exit(3)
	}
	report := noKeyChildReport{dir, os.Environ(), os.Getpid(), syscall.Getpgrp()}
	if err := noKeyJSON(filepath.Join(dir, "harness-report.json"), report); err != nil {
		os.Exit(4)
	}
	input, err := os.OpenFile(filepath.Join(dir, "harness-stdin.bin"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		os.Exit(5)
	}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(b)
			if n > 0 {
				input.Write(b[:n])
				input.Sync()
			}
			if err != nil {
				return
			}
		}
	}()
	fmt.Print(noKeyHarnessOutput)
	if mode == "exit" {
		return
	}
	if mode == "flood" {
		for {
			fmt.Print(strings.Repeat("harness-output-limit ", 4096))
		}
	}
	for {
		time.Sleep(time.Second)
	}
}

func noKeyChildCommand(t *testing.T, mode string) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []string{exe, "-test.run=^TestNoKeyCaptureChild$", "--", "--no-key-harness", mode}
}

func readNoKeyChunks(t *testing.T, out string, count int) []byte {
	t.Helper()
	var result []byte
	for i := 1; i <= count; i++ {
		b, err := os.ReadFile(filepath.Join(out, fmt.Sprintf("screen-%06d.raw", i)))
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, b...)
	}
	return result
}

func TestNoKeyCaptureIsolationAndNoInput(t *testing.T) {
	// These dummy values must not enter either the version-like probe or any
	// scenario. The parent directory holds a sentinel user configuration.
	user := t.TempDir()
	sentinel := filepath.Join(user, ".claude.json")
	if err := os.WriteFile(sentinel, []byte("user configuration sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, user)
	}
	for _, key := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "NODE_OPTIONS", "BASH_ENV", "CLAUDE_CONFIG_DIR_EXTRA"} {
		t.Setenv(key, "harness-secret-must-not-be-inherited")
	}
	scenarios := append([]noKeyScenario{{Name: "version-probe"}}, noKeyScenarios()...)
	for _, scenario := range scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			root := t.TempDir()
			fixture, err := prepareNoKeyFixture(filepath.Join(root, "fixture"), scenario)
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{fixture.Home, fixture.Config, fixture.Dir} {
				info, err := os.Stat(dir)
				if err != nil || info.Mode().Perm() != 0o700 {
					t.Fatalf("private fixture directory: %v, %v", info, err)
				}
			}
			for name, want := range scenario.Files {
				b, err := os.ReadFile(filepath.Join(fixture.Dir, name))
				if err != nil || string(b) != want {
					t.Fatalf("fixture %s: %q, %v", name, b, err)
				}
			}
			config, err := os.ReadFile(filepath.Join(fixture.Config, ".claude.json"))
			if err != nil || string(config) != noKeyOnboarding {
				t.Fatalf("onboarding config: %q, %v", config, err)
			}
			out := filepath.Join(root, "output")
			start := time.Now()
			result, err := recordNoKeyPTY(noKeyChildCommand(t, "wait"), fixture, out, 750*time.Millisecond)
			if err != nil || result.Stop != "deadline" || result.StdinBytes != 0 || time.Since(start) > 5*time.Second {
				t.Fatalf("bounded capture: %+v, %v, %v", result, err, time.Since(start))
			}
			if got := readNoKeyChunks(t, out, result.Chunks); !bytes.Equal(got, []byte(noKeyHarnessOutput)) {
				t.Fatalf("raw cursor/style bytes changed: %q", got)
			}
			b, err := os.ReadFile(filepath.Join(fixture.Dir, "harness-stdin.bin"))
			if err != nil || len(b) != 0 {
				t.Fatalf("expected zero stdin bytes: %q, %v", b, err)
			}
			b, err = os.ReadFile(filepath.Join(fixture.Dir, "harness-report.json"))
			if err != nil {
				t.Fatal(err)
			}
			var report noKeyChildReport
			if err := json.Unmarshal(b, &report); err != nil {
				t.Fatal(err)
			}
			realDir, err := filepath.EvalSymlinks(fixture.Dir)
			if err != nil || report.Dir != realDir {
				t.Fatalf("cwd isolation: got %q, want %q (%v)", report.Dir, realDir, err)
			}
			wantEnv := append([]string(nil), fixture.Env...)
			sort.Strings(wantEnv)
			sort.Strings(report.Env)
			if !reflect.DeepEqual(wantEnv, report.Env) {
				t.Fatalf("child environment differs from isolated allowlist: %q", report.Env)
			}
			for _, required := range []string{
				"HOME=" + fixture.Home, "CLAUDE_CONFIG_DIR=" + fixture.Config,
				"TMPDIR=" + filepath.Join(root, "fixture", "tmp"),
				"XDG_CONFIG_HOME=" + filepath.Join(fixture.Home, ".config"),
				"XDG_CACHE_HOME=" + filepath.Join(fixture.Home, ".cache"),
				"XDG_DATA_HOME=" + filepath.Join(fixture.Home, ".local", "share"),
			} {
				if !strings.Contains("\n"+strings.Join(report.Env, "\n")+"\n", "\n"+required+"\n") {
					t.Fatalf("missing isolated environment entry: %s", required)
				}
			}
			for _, entry := range report.Env {
				if strings.Contains(entry, user) || strings.Contains(entry, "harness-secret-must-not-be-inherited") {
					t.Fatalf("parent environment reached child: %q", entry)
				}
			}
			if report.PID != report.Session || report.Session == syscall.Getpgrp() {
				t.Fatalf("child did not lead its own process group: %+v", report)
			}
			if err := syscall.Kill(report.PID, 0); err != syscall.ESRCH {
				t.Fatalf("fixture child not reaped: %v", err)
			}
			if scenario.Home != (fixture.Dir == fixture.Home) {
				t.Fatal("home-folder launch isolation changed")
			}
		})
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "user configuration sentinel" {
		t.Fatalf("user configuration changed: %q, %v", b, err)
	}
}

func TestNoKeyCaptureRefusesExistingDestinations(t *testing.T) {
	root := t.TempDir()
	fixture, err := prepareNoKeyFixture(filepath.Join(root, "fixture"), noKeyScenarios()[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"directory", "file", "dangling-symlink"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(root, kind)
			switch kind {
			case "directory":
				err = os.Mkdir(path, 0o700)
			case "file":
				err = noKeyWrite(path, []byte("keep me"))
			case "dangling-symlink":
				err = os.Symlink(filepath.Join(root, "missing"), path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepareNoKeyFixture(path, noKeyScenarios()[0]); err == nil {
				t.Fatal("accepted existing fixture destination")
			}
			if _, err := recordNoKeyPTY(noKeyChildCommand(t, "wait"), fixture, path, time.Second); err == nil {
				t.Fatal("accepted existing recording destination")
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatal("existing destination removed:", err)
			}
			if kind == "file" {
				if b, _ := os.ReadFile(path); string(b) != "keep me" {
					t.Fatalf("overwrote existing file: %q", b)
				}
			}
		})
	}
}

func TestNoKeyCaptureTermination(t *testing.T) {
	// An unrelated child in our own process group must survive capture cleanup.
	args := noKeyChildCommand(t, "sibling")
	sibling := exec.Command(args[0], args[1:]...)
	if err := sibling.Start(); err != nil {
		t.Fatal(err)
	}
	siblingExit := make(chan error, 1)
	go func() { siblingExit <- sibling.Wait() }()
	defer func() { sibling.Process.Kill(); <-siblingExit }()
	for _, mode := range []string{"exit", "flood"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			fixture, err := prepareNoKeyFixture(filepath.Join(root, "fixture"), noKeyScenario{})
			if err != nil {
				t.Fatal(err)
			}
			result, err := recordNoKeyPTY(noKeyChildCommand(t, mode), fixture, filepath.Join(root, "output"), 5*time.Second)
			want := "pty-eof"
			if mode == "flood" {
				want = "output-limit"
			}
			if err != nil || result.Stop != want {
				t.Fatalf("termination: %+v, %v", result, err)
			}
		})
	}
	if err := sibling.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal("cleanup touched unrelated child:", err)
	}
	select {
	case err := <-siblingExit:
		// Preserve the result for the deferred cleanup.
		siblingExit <- err
		t.Fatal("unrelated child exited during capture:", err)
	default:
	}
}
