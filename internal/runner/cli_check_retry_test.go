package runner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// uncheckedAdapter is an adapter whose CLI reads as a version without captures.
type uncheckedAdapter struct {
	agent.Adapter
	version string
}

func (a uncheckedAdapter) CLIVersion(context.Context) (string, error) { return a.version, nil }
func (a uncheckedAdapter) CheckedVersion(string) bool                 { return false }

// A notice about an unchecked CLI that could not be queued leaves the
// version unrecorded: the next read tells again with the same key, and once
// a tell succeeds the version is not told again (#2969).
func TestUncheckedCLIRetriedAfterFailedTell(t *testing.T) {
	ctx := context.Background()
	var keys []string
	fail := true
	r := &Runner{Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Adapters: map[string]agent.Adapter{"fake": uncheckedAdapter{version: "2.1.999"}},
		TellUncheckedCLI: func(_ context.Context, key string, n UncheckedCLI) error {
			if n != (UncheckedCLI{Agent: "fake", Version: "2.1.999"}) {
				t.Errorf("told %+v", n)
			}
			keys = append(keys, key)
			if fail {
				return errors.New("not queued")
			}
			return nil
		}}
	const key = "unchecked-cli:fake:2.1.999"

	if r.checkCLIVersions(ctx) {
		t.Fatal("a failed tell reported the check as done")
	}
	if !slices.Equal(keys, []string{key}) {
		t.Fatalf("first read told %q", keys)
	}
	if r.checkCLIVersions(ctx) {
		t.Fatal("a second failed tell reported the check as done")
	}
	if !slices.Equal(keys, []string{key, key}) {
		t.Fatalf("a read after a failed tell told %q, want the same key again", keys)
	}

	fail = false
	if !r.checkCLIVersions(ctx) {
		t.Fatal("a successful tell reported the check as not done")
	}
	if !slices.Equal(keys, []string{key, key, key}) {
		t.Fatalf("told %q, want the same key a third time", keys)
	}
	for range 2 {
		if !r.checkCLIVersions(ctx) {
			t.Fatal("a read after a successful tell reported the check as not done")
		}
	}
	if len(keys) != 3 {
		t.Fatalf("told %q after a successful tell, want no more", keys)
	}
}
