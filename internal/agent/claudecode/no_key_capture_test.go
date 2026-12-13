package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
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
	done := make(chan struct{})
	readerDone := make(chan struct{})
	defer func() {
		close(done)
		killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			err = errors.Join(err, killErr)
		}
		terminal.Close()
		<-readerDone
		if waitErr := cmd.Wait(); waitErr != nil {
			result.Exit = waitErr.Error()
		}
	}()
	type read struct {
		b   []byte
		err error
	}
	reads := make(chan read)
	go func() {
		defer close(readerDone)
		for {
			b := make([]byte, 32*1024)
			n, err := terminal.Read(b)
			select {
			case reads <- read{b[:n], err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			result.Stop = "deadline"
			return result, nil
		case r := <-reads:
			if len(r.b) > 0 {
				result.Chunks++
				result.Bytes += len(r.b)
				if err := noKeyWrite(filepath.Join(out, fmt.Sprintf("screen-%06d.raw", result.Chunks)), r.b); err != nil {
					return result, err
				}
				if result.Bytes >= 8*1024*1024 || result.Chunks >= 4096 {
					result.Stop = "output-limit"
					return result, nil
				}
			}
			if r.err != nil {
				// Linux returns EIO at PTY EOF, macOS returns io.EOF.
				if !errors.Is(r.err, io.EOF) && !errors.Is(r.err, syscall.EIO) {
					return result, r.err
				}
				result.Stop = "pty-eof"
				return result, nil
			}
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
			result, runErr := recordNoKeyPTY(argv, fixture, out, 15*time.Second)
			metadata := struct {
				Evidence     string        `json:"evidence"`
				Version      string        `json:"cli_version"`
				Scenario     noKeyScenario `json:"scenario"`
				Config       string        `json:"config_json"`
				Arguments    []string      `json:"arguments"`
				Rows, Cols   int
				BoundSeconds int            `json:"bound_seconds"`
				Result       noKeyRecording `json:"result"`
			}{"unclassified raw observation; manual inspection required", strings.TrimSpace(version.String()), scenario, noKeyOnboarding, argv[1:], 24, 80, 15, result}
			if err := noKeyJSON(filepath.Join(out, "metadata.json"), metadata); err != nil {
				t.Fatal(err)
			}
			if runErr != nil {
				t.Fatal(runErr)
			}
			t.Logf("raw observation only: %+v; no dialog or parser acceptance asserted", result)
		})
	}
}
