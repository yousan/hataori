package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const rebindProcessExit = 73

// These are synthetic database fixtures, not captured agent output. The parent
// closes its store before launching the sole writer and reopens only after Wait.
func TestRebindSessionSourceProcessDeath(t *testing.T) {
	for _, phase := range []string{"before_commit", "after_commit"} {
		t.Run(phase, func(t *testing.T) {
			s, root := rebindFixture(t)
			before := rebindSnapshot(t, s)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			rebindProcessCrash(t, root, phase)
			s = openStore(t, root)
			want := before
			if phase == "after_commit" {
				want = rebindProcessCommitted(before)
			}
			if got := rebindSnapshot(t, s); !slices.Equal(got, want) {
				t.Fatalf("%s crash changed durable rows:\ngot:\n%s\nwant:\n%s", phase, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if phase == "after_commit" {
				if err := rebind(s, rebindRequest()); !errors.Is(err, ErrSourceRebindRefused) {
					t.Fatalf("replay after lost acknowledgement: %v, want refusal", err)
				}
				if got := rebindSnapshot(t, s); !slices.Equal(got, want) {
					t.Fatalf("refused replay mutated rows:\n%s", strings.Join(got, "\n"))
				}
			}
		})
	}
}

func rebindProcessCommitted(before []string) []string {
	want := slices.Clone(before)
	old := rebindOld.Handle + "|" + rebindOld.Generation
	new := rebindNew.Handle + "|" + rebindNew.Generation
	for i, row := range want {
		switch row {
		case "source|1||" + old:
			want[i] = "source|1||" + new
		case "proof|1|1|d1|" + old:
			want[i] = "proof|1|1|d1|" + new
		case "proof|1|3|d3|" + old:
			want[i] = "proof|1|3|d3|" + new
		}
	}
	return want
}

func rebindProcessCrash(t *testing.T, root, phase string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The deadline is only a hang guard. The two pipes, rather than elapsed
	// time, determine when the helper exits at the selected transaction boundary.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRebindSessionSourceProcessHelper$")
	cmd.Env = append(os.Environ(), "HATAORI_REBIND_PROCESS_ROOT="+root, "HATAORI_REBIND_PROCESS_PHASE="+phase)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	crash, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer crash.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		cancel()
		if !waited {
			_ = cmd.Wait() // reap on every failure path, including a pipe error
		}
	}()
	var signal [1]byte
	if _, err := io.ReadFull(ready, signal[:]); err != nil {
		// Reap before reading stderr: exec may still be copying into its buffer.
		cancel()
		waitErr := cmd.Wait()
		waited = true
		t.Fatalf("helper boundary: %v (wait: %v)\n%s", err, waitErr, stderr.String())
	}
	if signal[0] != 'R' {
		t.Fatalf("helper boundary signal %q, want R", signal)
	}
	if _, err := crash.Write([]byte{'X'}); err != nil {
		t.Fatal(err)
	}
	// Drain before Wait closes StdoutPipe, so extra acknowledgement bytes
	// cannot be hidden by the parent closing its read end.
	rest, readErr := io.ReadAll(ready)
	err = cmd.Wait()
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != rebindProcessExit {
		t.Fatalf("helper exit: %v, want %d\n%s", err, rebindProcessExit, stderr.String())
	}
	// A successful test return would emit PASS after the boundary signal.
	// No acknowledgement may escape after the committed operation either.
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(rest) != 0 {
		t.Fatalf("unexpected helper acknowledgement: %q", rest)
	}
}

func TestRebindSessionSourceProcessHelper(t *testing.T) {
	root := os.Getenv("HATAORI_REBIND_PROCESS_ROOT")
	if root == "" {
		return
	}
	phase := os.Getenv("HATAORI_REBIND_PROCESS_PHASE")
	if phase != "before_commit" && phase != "after_commit" {
		t.Fatalf("unknown crash boundary %q", phase)
	}
	s := openStore(t, root)
	die := func() {
		t.Helper()
		if _, err := os.Stdout.Write([]byte{'R'}); err != nil {
			t.Fatal(err)
		}
		var signal [1]byte
		if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil {
			t.Fatal(err)
		}
		if signal[0] != 'X' {
			t.Fatalf("crash signal %q, want X", signal)
		}
		// Skip transaction rollback, Store.Close and testing cleanups, as a
		// disappearing process would. Only the parent owns the temporary root.
		os.Exit(rebindProcessExit)
	}
	err := s.Update(context.Background(), func(tx *Tx) error {
		if err := tx.RebindSessionSource(context.Background(), rebindRequest()); err != nil {
			return err
		}
		if phase == "before_commit" {
			die() // both updates finished; the enclosing Update has not committed
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	die() // Update committed, but the caller has not acknowledged its result
}
