package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// wokenFollower is the follower a local wake gives session 1: the session
// runs again over a clean source, and nothing is carried over from the
// follower that recorded its io_error.
func wokenFollower(t *testing.T, st *store.Store, dir string) *live {
	t.Helper()
	if _, err := st.DB.Exec(`UPDATE sessions SET state='running',log_offset=0,log_start=0,screen_offset=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, host.EventsFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &live{id: 1, dir: dir, adapter: ad, codec: ad.NewCodec(agent.Spec{}), files: map[string]int64{},
		io: &machineio.Local{Dir: dir}, sources: map[string]machineio.Source{}, ready: true}
}

func ioError(t *testing.T, st *store.Store) string {
	t.Helper()
	var reason string
	if err := st.DB.QueryRow(`SELECT io_error FROM sessions WHERE id=1`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	return reason
}

// A session ended for an oversize source line and then woken no longer
// reports its I/O paused once its new agent has stepped without a read
// error (#2048).
func TestOversizeLineIOErrorClearedAfterWake(t *testing.T) {
	x := storedReader(t, claudeCodec(t))
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	x.lv.adapter = ad
	x.r.Machine = &session.Machine{Store: x.r.Store}
	if err := os.WriteFile(filepath.Join(x.lv.dir, host.EventsFile), make([]byte, (64<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	x.lv.io, x.lv.sources, x.lv.ready = &machineio.Local{Dir: x.lv.dir}, map[string]machineio.Source{}, true
	if x.r.step(x.lv) {
		t.Fatal("the session is still followed after an oversize line")
	}
	if reason := ioError(t, x.r.Store); !strings.Contains(reason, "line exceeding the 64 MiB") {
		t.Fatalf("io_error before the wake: %q", reason)
	}

	lv := wokenFollower(t, x.r.Store, x.lv.dir)
	for range 3 {
		x.r.step(lv)
	}
	if lv.readErr != nil {
		t.Fatalf("the woken follower has a read error: %v", lv.readErr)
	}
	if reason := ioError(t, x.r.Store); reason != "" {
		t.Errorf("io_error after a clean step of the woken agent: %q", reason)
	}
}

// The same holds for a session refused as an incomplete take-in.
func TestIncompleteTakeInIOErrorClearedAfterWake(t *testing.T) {
	f := newTakeInRecovery(t, 5)
	if err := f.r.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reason := ioError(t, f.r.Store); !strings.Contains(reason, "incomplete take-in") {
		t.Fatalf("io_error before the wake: %q", reason)
	}

	lv := wokenFollower(t, f.r.Store, f.spec.StateDir)
	for range 3 {
		f.r.step(lv)
	}
	if lv.readErr != nil {
		t.Fatalf("the woken follower has a read error: %v", lv.readErr)
	}
	if reason := ioError(t, f.r.Store); reason != "" {
		t.Errorf("io_error after a clean step of the woken agent: %q", reason)
	}
}

// A clean step leaves core's placement reasons to the launch that clears
// them.
func TestCleanStepKeepsPlacementIOError(t *testing.T) {
	for _, reason := range []string{core.ErrPlacementWait.Error(), core.PlacementCanceledReason} {
		x := storedReader(t, claudeCodec(t))
		x.r.Machine = &session.Machine{Store: x.r.Store}
		if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET io_error=? WHERE id=1`, reason); err != nil {
			t.Fatal(err)
		}
		lv := wokenFollower(t, x.r.Store, x.lv.dir)
		x.r.step(lv)
		if lv.readErr != nil {
			t.Fatalf("read error: %v", lv.readErr)
		}
		if got := ioError(t, x.r.Store); got != reason {
			t.Errorf("io_error %q became %q", reason, got)
		}
	}
}
