package discord

import (
	"os/exec"
	"testing"
)

func TestLayoutCaptureToolOffline(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is required for the offline layout capture checks")
	}
	cmd := exec.Command(python, "-B", "-m", "unittest", "-v", "test_capture_layout.py")
	cmd.Dir = "testdata"
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline layout capture checks: %v\n%s", err, out)
	}
}

func TestLayoutScrubToolOffline(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is required for the offline layout scrub checks")
	}
	cmd := exec.Command(python, "-B", "-m", "unittest", "-v", "test_scrub_layout.py")
	cmd.Dir = "testdata"
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline layout scrub checks: %v\n%s", err, out)
	}
}
