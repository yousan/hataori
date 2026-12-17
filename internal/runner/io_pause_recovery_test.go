package runner

import (
	"bytes"
	"context"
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

// Empty retained ranges let warm succeed without reading the replaced source.
// Observe every database transition, including a clear undone in the same step.
func TestIOPauseRetainedUntilReadRecovery(t *testing.T) {
	for _, followed := range []bool{false, true} {
		name := "events"
		if followed {
			name = "followed"
		}
		t.Run(name, func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			ad, err := claudecode.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			x.lv.adapter = ad
			x.lv.io = &machineio.Local{Dir: x.lv.dir}
			x.lv.sources = map[string]machineio.Source{}
			x.lv.ready = true
			var logs bytes.Buffer
			x.r.Log = slog.New(slog.NewTextHandler(&logs, nil))
			for _, q := range []string{
				`CREATE TABLE pause_transitions (session_id INTEGER, reason TEXT)`,
				`CREATE TRIGGER record_pause AFTER UPDATE OF io_error ON sessions
				 WHEN old.io_error != new.io_error BEGIN
				 INSERT INTO pause_transitions VALUES (new.id, new.io_error); END`,
			} {
				if _, err := x.r.Store.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			events := filepath.Join(x.lv.dir, host.EventsFile)
			if err := os.WriteFile(events, nil, 0600); err != nil {
				t.Fatal(err)
			}
			path, sourceName := events, ""
			if followed {
				path = filepath.Join(x.lv.dir, "transcript.jsonl")
				sourceName = path
				x.lv.files[path] = 0
				if _, err := x.r.Store.DB.Exec(`INSERT INTO session_files (session_id,path,start,offset) VALUES (1,?,0,0)`, path); err != nil {
					t.Fatal(err)
				}
			}
			src, err := x.r.sourceFor(x.lv, sourceName)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := x.r.Store.DB.Exec(`INSERT INTO session_io_sources (session_id,path,handle,generation) VALUES (1,?,?,?)`, src.Name, src.Handle, src.Generation); err != nil {
				t.Fatal(err)
			}
			original := path + ".original"
			if err := os.Rename(path, original); err != nil {
				t.Fatal(err)
			}
			// A committed capture supplies unread bytes; no parser input is invented.
			replacement, err := os.ReadFile(filepath.Join(captures, "plain/transcript.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, replacement, 0600); err != nil {
				t.Fatal(err)
			}
			assertPause := func(reason string, warnings, transitions int) {
				t.Helper()
				if got := ioError(t, x.r.Store); got != reason {
					t.Errorf("io_error = %q, want %q", got, reason)
				}
				if n := strings.Count(logs.String(), "session I/O paused"); n != warnings {
					t.Errorf("pause warnings = %d, want %d", n, warnings)
				}
				var n int
				if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pause_transitions`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != transitions {
					t.Errorf("pause transitions = %d, want %d", n, transitions)
				}
			}
			for range 10 {
				if !x.r.step(x.lv) {
					t.Fatal("a read failure ended the follower")
				}
				assertPause("session read: replaced", 1, 1)
				if x.lv.readErr == nil || x.lv.offset != 0 || x.lv.files[sourceName] != 0 || x.lv.sources[sourceName] != src {
					t.Fatalf("failure lost pause, advanced offsets or adopted source: %+v", x.lv)
				}
			}
			var offset, reads int
			var handle, generation string
			if err := x.r.Store.DB.QueryRow(`SELECT log_offset, (SELECT count(*) FROM session_reads), handle, generation
			 FROM sessions JOIN session_io_sources ON session_id=id WHERE id=1 AND path=?`, sourceName).Scan(&offset, &reads, &handle, &generation); err != nil {
				t.Fatal(err)
			}
			if offset != 0 || reads != 0 || handle != src.Handle || generation != src.Generation {
				t.Fatalf("failed reads changed retained evidence: %d %d %q %q", offset, reads, handle, generation)
			}

			// Restoring the original inode recovers without adopting the replacement.
			if err := os.Rename(original, path); err != nil {
				t.Fatal(err)
			}
			x.r.step(x.lv)
			assertPause("", 1, 2)
			if x.lv.readErr != nil || x.lv.warmPending {
				t.Fatalf("successful read did not recover: %v warm=%v", x.lv.readErr, x.lv.warmPending)
			}
			if err := os.Rename(path, original); err != nil {
				t.Fatal(err)
			}
			x.r.step(x.lv)
			assertPause("session read: missing", 2, 3)
			if err := os.WriteFile(path, replacement, 0600); err != nil {
				t.Fatal(err)
			}
			x.r.step(x.lv)
			assertPause("session read: replaced", 3, 4)

			// The same reason in another session is independently visible.
			if _, err := x.r.Store.DB.Exec(`INSERT INTO sessions (id,thread_id,agent,state,created_at,updated_at) VALUES (2,1,'test','running',0,0)`); err != nil {
				t.Fatal(err)
			}
			other := &live{id: 2}
			x.r.pauseIO(other, &machineio.ReadError{State: "replaced"})
			x.r.pauseIO(other, &machineio.ReadError{State: "replaced"})
			assertPause("session read: replaced", 4, 5)
			var otherReason string
			if err := x.r.Store.DB.QueryRowContext(context.Background(), `SELECT io_error FROM sessions WHERE id=2`).Scan(&otherReason); err != nil || otherReason != "session read: replaced" {
				t.Fatalf("other session pause = %q, %v", otherReason, err)
			}
		})
	}
}
