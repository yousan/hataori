package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The subprocess is a real failing Go fixture, never an Electron/native run.
// Its captured output is retained under testdata for the driver checks.
func TestDesktopFixtureDiagnostics1389(t *testing.T) {
	if os.Getenv("HATAORI_DIAGNOSTIC_CAPTURE_1389") == "1" {
		fmt.Fprintln(os.Stdout, "fixture stdout before injected failure")
		fmt.Fprintln(os.Stderr, "fixture stderr before injected failure")
		t.Fatal("INJECTED_FIXTURE_FAILURE_1389")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			t.Fatal("Node is required for fixture-driver CI checks")
		}
		t.Skip("Node is required for isolated fixture-driver checks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, binary, "-test.run=^TestDesktopFixtureDiagnostics1389$", "-test.v")
	child.Env = append(os.Environ(), "HATAORI_DIAGNOSTIC_CAPTURE_1389=1")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := child.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("expected injected Go fixture failure, got %v", err)
	}
	scratch := t.TempDir()
	for name, data := range map[string][]byte{"stdout": stdout.Bytes(), "stderr": stderr.Bytes()} {
		if err := os.WriteFile(filepath.Join(scratch, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(ctx, node, "--experimental-vm-modules", filepath.Join("testdata", "desktop-first-turn-check.mjs"), filepath.Join(scratch, "stdout"), filepath.Join(scratch, "stderr"))
	out, err := cmd.CombinedOutput()
	t.Logf("isolated driver checks (no Electron/native launch):\n%s", out)
	if err != nil {
		t.Fatalf("fixture-driver checks: %v", err)
	}
	// Temporary CI negative control for #1389: ordinary non-verbose go test
	// hides passing-test logs. Remove only after linking this failed run.
	t.Fatal("INTENTIONAL_CI_NEGATIVE_CONTROL_1389: expose the injected fixture failure log")
}
