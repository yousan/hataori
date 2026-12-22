package runner

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
)

// A line over the batch bound cannot be read past: the session ends with a
// stable io_error instead of reading the same batch again on every poll.
// Domain bytes test framing, not a codec.
func TestSourceLineTooLongEndsSession(t *testing.T) {
	x := storedReader(t, claudeCodec(t))
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	x.lv.adapter = ad // a rebuilt codec, as on a step after a paused one
	x.r.Machine = &session.Machine{Store: x.r.Store}
	var logs bytes.Buffer
	x.r.Log = slog.New(slog.NewTextHandler(&logs, nil))
	if err := os.WriteFile(filepath.Join(x.lv.dir, host.EventsFile), bytes.Repeat([]byte("x"), (64<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	src := &countedSourceRead{Session: &machineio.Local{Dir: x.lv.dir}}
	x.lv.io, x.lv.sources, x.lv.ready = src, map[string]machineio.Source{}, true

	following := x.r.step(x.lv)
	firstBatch := src.bytes
	if firstBatch == 0 || firstBatch > (64<<20)+1 {
		t.Fatalf("first step read %d bytes", firstBatch)
	}
	for range 10 {
		if x.r.step(x.lv) {
			following = true
		}
	}
	if following {
		t.Error("the session is still followed after an oversize line")
	}
	if src.bytes != firstBatch {
		t.Errorf("10 more steps read %d more bytes", src.bytes-firstBatch)
	}
	if n := strings.Count(logs.String(), "session I/O paused"); n != 1 {
		t.Errorf("%q logged %d times", "session I/O paused", n)
	}
	if !errors.Is(x.lv.readErr, errSourceLineTooLong) {
		t.Errorf("read error: %v", x.lv.readErr)
	}
	var state, visible string
	if err := x.r.Store.DB.QueryRow(`SELECT state, io_error FROM sessions WHERE id=1`).Scan(&state, &visible); err != nil {
		t.Fatal(err)
	}
	if state == "running" || !strings.Contains(visible, "line exceeding the 64 MiB") {
		t.Errorf("state=%s io_error=%q", state, visible)
	}
}
