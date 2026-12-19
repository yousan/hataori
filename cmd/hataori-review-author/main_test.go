package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefusalProducesNoReceiptOrPrivateDetails(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private-missing-instance")
	for _, args := range [][]string{
		nil,
		{"--root", root, "--thread", "1", "--repo", "example/project", "--pull", "1", "--head", strings.Repeat("a", 40)},
		{"--unknown-private-flag", root},
	} {
		var out, stderr bytes.Buffer
		if code := run(context.Background(), args, &out, &stderr); code == 0 || out.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), root) {
			t.Fatalf("invalid refusal: exit=%d stdout=%q stderr=%q", code, out.String(), stderr.String())
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("refusal created instance files")
	}
}
