package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// These are setup definitions, not claimed observations of Claude's screen.
const noKeyCommand = `---
description: Does x.
hooks:
  PreToolUse:
    - matcher: Bash
      hooks:
        - type: command
          command: "true"
---

Do x.
`

const noKeySettings = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"true"}]}]}}` + "\n"
const noKeyOnboarding = `{"hasCompletedOnboarding":true,"theme":"dark"}` + "\n"

type noKeyScenario struct {
	Name  string            `json:"name"`
	Home  bool              `json:"launch_from_home"`
	Files map[string]string `json:"files"`
}

func noKeyScenarios() []noKeyScenario {
	return []noKeyScenario{
		{"trust_command_hooks", false, map[string]string{".claude/commands/x.md": noKeyCommand}},
		{"trust_command_hooks_settings", false, map[string]string{".claude/commands/x.md": noKeyCommand, ".claude/settings.json": noKeySettings}},
		{"trust_home", true, map[string]string{}},
		{"trust_home_settings", true, map[string]string{".claude/settings.json": noKeySettings}},
		{"trust_home_command_hooks", true, map[string]string{".claude/commands/x.md": noKeyCommand}},
	}
}

type noKeyFixture struct {
	Home, Config, Dir string
	Env               []string
}

// root must be new. No existing directory, including a dangling symlink, is
// adopted. The caller retains all fixture files for inspection; no removal is
// performed by the collector.
func prepareNoKeyFixture(root string, scenario noKeyScenario) (noKeyFixture, error) {
	var f noKeyFixture
	if err := os.Mkdir(root, 0o700); err != nil {
		return f, err
	}
	f.Home, f.Config = filepath.Join(root, "home"), filepath.Join(root, "config")
	f.Dir = filepath.Join(root, "workspace")
	if scenario.Home {
		f.Dir = f.Home
	}
	for _, dir := range []string{f.Home, f.Config, f.Dir, filepath.Join(root, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return f, err
		}
	}
	if err := noKeyWrite(filepath.Join(f.Config, ".claude.json"), []byte(noKeyOnboarding)); err != nil {
		return f, err
	}
	for name, contents := range scenario.Files {
		if !filepath.IsLocal(name) {
			return f, fmt.Errorf("non-local fixture path: %q", name)
		}
		path := filepath.Join(f.Dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return f, err
		}
		if err := noKeyWrite(path, []byte(contents)); err != nil {
			return f, err
		}
	}
	// Deliberate allowlist: no credentials, user settings, plugins, shell startup
	// variables, agent options or caller-supplied XDG paths reach either probe.
	f.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + f.Home,
		"CLAUDE_CONFIG_DIR=" + f.Config, "TMPDIR=" + filepath.Join(root, "tmp"),
		"XDG_CONFIG_HOME=" + filepath.Join(f.Home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(f.Home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(f.Home, ".local", "share"),
		"TERM=xterm-256color", "LANG=C.UTF-8", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "BROWSER=true",
	}
	return f, nil
}

func noKeyWrite(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

type noKeyRecording struct {
	Stop       string `json:"stop"`
	Chunks     int    `json:"chunks"`
	Bytes      int    `json:"bytes"`
	Exit       string `json:"exit"`
	StdinBytes int    `json:"stdin_bytes"`
}

// recordNoKeyPTY never constructs a codec or uses a PTY write operation. Even
// terminal query replies are withheld. The child leads a fresh session/process
// group (pty.StartWithSize); signal only that group, before reaping its leader
// so its numeric id cannot be reused underneath cleanup.
func recordNoKeyPTY(argv []string, fixture noKeyFixture, out string, bound time.Duration) (result noKeyRecording, err error) {
	if len(argv) == 0 || bound <= 0 || bound > time.Minute {
		return result, errors.New("expected command and a bound in (0, 1m]")
	}
	if err := os.Mkdir(out, 0o700); err != nil {
		return result, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = fixture.Dir, fixture.Env
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		return result, err
	}
	defer func() {
		killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			// Keep Wait bounded even if group signaling was refused. The
			// direct child is still ours and has not been reaped.
			cmd.Process.Kill()
		}
		terminal.Close()
		waitErr := cmd.Wait()
		if waitErr != nil {
			result.Exit = waitErr.Error()
		}
		// Darwin can return EPERM for a group containing only zombies.
		// Accept that pattern only after PTY EOF and a normal exit;
		// other permission errors remain collection failures.
		completedDarwin := runtime.GOOS == "darwin" && result.Stop == "pty-eof" && cmd.ProcessState != nil && cmd.ProcessState.Exited() && errors.Is(killErr, syscall.EPERM)
		if killErr != nil && !errors.Is(killErr, syscall.ESRCH) && !completedDarwin {
			err = errors.Join(err, killErr)
		}
	}()
	// Use nonblocking syscalls and bounded poll directly. os.File.Read can
	// remain blocked on macOS even after Close if another session holds the
	// slave. No goroutine, terminal query reply or PTY writer is needed.
	fd := int(terminal.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		return result, err
	}
	deadline := time.Now().Add(bound)
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	b := make([]byte, 32*1024)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			result.Stop = "deadline"
			return result, nil
		}
		if _, err := unix.Poll(poll, int(min(100, max(1, remaining.Milliseconds())))); err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return result, err
		}
		if poll[0].Revents == 0 {
			continue
		}
		n, readErr := syscall.Read(fd, b)
		if n > 0 {
			result.Chunks++
			result.Bytes += n
			if err := noKeyWrite(filepath.Join(out, fmt.Sprintf("screen-%06d.raw", result.Chunks)), b[:n]); err != nil {
				return result, err
			}
			if result.Bytes >= 8*1024*1024 || result.Chunks >= 4096 {
				result.Stop = "output-limit"
				return result, nil
			}
		}
		if errors.Is(readErr, syscall.EAGAIN) || errors.Is(readErr, syscall.EINTR) {
			continue
		}
		// Linux returns EIO at PTY EOF; macOS returns a zero-byte read.
		if errors.Is(readErr, syscall.EIO) || (readErr == nil && n == 0) {
			result.Stop = "pty-eof"
			return result, nil
		}
		if readErr != nil {
			return result, readErr
		}
	}
}

func noKeyJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return noKeyWrite(path, append(b, '\n'))
}

// TestCollectNoKeyTrust is the only real-CLI entry point. Both the explicit
// opt-in and a fresh output path are required; ordinary tests never find or
// launch Claude. The version probe has separate empty HOME/config/cwd too.
func TestCollectNoKeyTrust(t *testing.T) {
	if os.Getenv("HATAORI_COLLECT_NO_KEY_TRUST") != "1" {
		t.Skip("explicit later collection only; see testdata/NO_KEY_CAPTURES.md")
	}
	raw := os.Getenv("HATAORI_CAPTURE_DIR")
	if raw == "" {
		t.Fatal("set HATAORI_CAPTURE_DIR to a new private directory")
	}
	raw, err := filepath.Abs(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(raw, 0o700); err != nil {
		t.Fatal(err)
	}
	// Keep launches away from the output destination's ancestors: that path
	// might be inside a repository with its own Claude configuration.
	fixtures, err := os.MkdirTemp("", "capture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("private fixtures retained for inspection: %s", fixtures)
	command := os.Getenv("HATAORI_CAPTURE_CLAUDE")
	if command == "" {
		command = "claude"
	}
	command, err = exec.LookPath(command)
	if err != nil {
		t.Fatal(err)
	}
	command, err = filepath.Abs(command)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := prepareNoKeyFixture(filepath.Join(fixtures, "version"), noKeyScenario{})
	if err != nil {
		t.Fatal(err)
	}
	versionOut := filepath.Join(raw, "version-probe")
	vr, err := recordNoKeyPTY([]string{command, "--version"}, probe, versionOut, 5*time.Second)
	if err != nil || vr.Stop != "pty-eof" || vr.Exit != "" {
		t.Fatalf("version probe: %+v, %v", vr, err)
	}
	var version strings.Builder
	for i := 1; i <= vr.Chunks; i++ {
		b, err := os.ReadFile(filepath.Join(versionOut, fmt.Sprintf("screen-%06d.raw", i)))
		if err != nil {
			t.Fatal(err)
		}
		version.Write(b)
	}
	if strings.TrimSpace(version.String()) == "" {
		t.Fatal("empty CLI version")
	}
	if err := noKeyWrite(filepath.Join(raw, "VERSION"), []byte(strings.TrimSpace(version.String())+"\n"+time.Now().UTC().Format("2006-01-02")+"\n")); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range noKeyScenarios() {
		t.Run(scenario.Name, func(t *testing.T) {
			fixture, err := prepareNoKeyFixture(filepath.Join(fixtures, scenario.Name), scenario)
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(raw, scenario.Name)
			argv := []string{command, "--permission-mode", "default"}
			result, err := captureNoKeyScenario(argv, fixture, out, 15*time.Second, scenario, strings.TrimSpace(version.String()))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("raw observation only: %+v; no dialog or parser acceptance asserted", result)
		})
	}
}

// Save metadata only after this invocation successfully reserved and recorded
// its output. In particular, a refused destination must receive no writes.
func captureNoKeyScenario(argv []string, fixture noKeyFixture, out string, bound time.Duration, scenario noKeyScenario, version string) (noKeyRecording, error) {
	result, err := recordNoKeyPTY(argv, fixture, out, bound)
	if err != nil {
		return result, err
	}
	metadata := struct {
		Evidence     string         `json:"evidence"`
		Version      string         `json:"cli_version"`
		Scenario     noKeyScenario  `json:"scenario"`
		Config       string         `json:"config_json"`
		Arguments    []string       `json:"arguments"`
		Rows         int            `json:"rows"`
		Cols         int            `json:"cols"`
		BoundSeconds float64        `json:"bound_seconds"`
		Result       noKeyRecording `json:"result"`
	}{"unclassified raw observation; manual inspection required", version, scenario, noKeyOnboarding, argv[1:], 24, 80, bound.Seconds(), result}
	return result, noKeyJSON(filepath.Join(out, "metadata.json"), metadata)
}
