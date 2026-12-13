package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/desktopsetup"
)

// The desktop app reads this exact stderr to tell "no login launcher is
// registered" apart from a damaged instance (#1821). Its tests read the same
// file, so the capture stays the command's real output.
func TestDesktopLoginInfoWithoutRegistrationSaysNoneIsRegistered(t *testing.T) {
	t.Parallel()
	parent, err := os.MkdirTemp("/tmp", "desktop-login-info-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	r, err := desktopsetup.LocalRoot(filepath.Join(parent, "default"))
	if err != nil {
		t.Fatal(err)
	}
	root := r.Name()
	r.Close()
	var stdout, stderr bytes.Buffer
	code := desktopMain(context.Background(), []string{"login-info", "--root", root}, nil, &stdout, &stderr)
	if code != exitError || stdout.Len() != 0 {
		t.Fatalf("login-info without a registration: code=%d stdout=%q", code, stdout.String())
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "desktop", "test", "testdata", "login-info-none.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	if stderr.String() != string(want) {
		t.Fatalf("stderr = %q, want the capture %q", stderr.String(), want)
	}
}
