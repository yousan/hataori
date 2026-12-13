package discord

import (
	"os"
	"os/exec"
	"testing"
)

func TestCommandLocalizationCollectorOffline(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is required to check the offline capture collector")
	}
	cmd := exec.Command(python, "testdata/test_capture_command_localizations.py")
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline command localization collector: %v\n%s", err, out)
	}
}
