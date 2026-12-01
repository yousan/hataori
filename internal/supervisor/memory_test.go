package supervisor

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

func TestMemoryFingerprintsAndCaps(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("SOUL.md", strings.Repeat("a", UserFileMax+1))
	write("notes/plan.md", "one")
	write("notes/large.md", strings.Repeat("a", FileMax+1))
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "notes", "link")); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]string {
		t.Helper()
		got, err := s.memory(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := read()
	if !strings.HasPrefix(before["SOUL.md"], "stat:") || !strings.HasPrefix(before["notes/large.md"], "stat:") || strings.HasPrefix(before["notes/plan.md"], "stat:") {
		t.Fatalf("fingerprints: %v", before)
	}
	// Same-length content changes are found even if mtime is unchanged.
	st, err := os.Stat(filepath.Join(dir, "notes/plan.md"))
	if err != nil {
		t.Fatal(err)
	}
	write("notes/plan.md", "two")
	if err := os.Chtimes(filepath.Join(dir, "notes/plan.md"), st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	after := read()
	if after["notes/plan.md"] == before["notes/plan.md"] {
		t.Fatal("a content change with unchanged metadata was lost")
	}
	// Skipped large files change on mtime or size, without reading them.
	later := st.ModTime().Add(time.Hour)
	for _, name := range []string{"SOUL.md", "notes/large.md"} {
		if err := os.Chtimes(filepath.Join(dir, name), later, later); err != nil {
			t.Fatal(err)
		}
	}
	after = read()
	for _, name := range []string{"SOUL.md", "notes/large.md"} {
		if before[name] == after[name] {
			t.Fatalf("metadata change lost: %s", name)
		}
	}
	if err := os.Remove(filepath.Join(dir, "notes/plan.md")); err != nil {
		t.Fatal(err)
	}
	changes := memoryChanges(1, before, read())
	found := false
	for _, c := range changes {
		if c.Name == "notes/plan.md" && c.Now == "" {
			found = true
		}
	}
	if !found {
		t.Fatal("removed note not named")
	}
	for name := range after {
		if strings.Contains(name, "link") {
			t.Fatalf("followed link: %q", name)
		}
	}
	many := map[string]string{}
	for i := range memoryNoticeMax + 5 {
		many[strings.Repeat("a", i+1)] = "hash"
	}
	told := map[string]string{}
	first := memoryChanges(1, told, many)
	if len(first) != memoryNoticeMax {
		t.Fatalf("cap: %d", len(first))
	}
	for _, c := range first {
		told[c.Name] = c.Now
	}
	if len(memoryChanges(1, told, many)) != 5 {
		t.Fatal("capped changes were lost")
	}
}

// Revoking the old token does not stop a file call already in flight. Its
// response must acknowledge that caller, never the replacement's baseline.
func TestFileAcknowledgementStaysWithBoundSession(t *testing.T) {
	for _, op := range []string{control.FilesRead, control.FilesWrite} {
		t.Run(op, func(t *testing.T) {
			f := newFilesFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tokens := &recordingTokens{}
			s := &Sessions{Core: &core.Core{Store: f.files.Store}, Files: f.files, Tokens: tokens, Log: f.files.Log, Scopes: map[string]Scope{"c1": {Autonomy: Propose}}}
			put(t, f.dir, "notes/plan.md", "before")
			sessionOf(t, s.Core, filesConv, 10)
			if err := s.given(ctx, 10, f.dir, ReadUserFiles(f.dir)); err != nil {
				t.Fatal(err)
			}
			if _, err := s.bind(ctx, 10, filesConv, "c1", t.TempDir(), true); err != nil {
				t.Fatal(err)
			}
			oldAPI := tokens.bound[0]
			hook := "opening"
			if op == control.FilesWrite {
				hook = "written"
			}
			replaced := false
			f.files.Hook = func(step string) {
				if step != hook || replaced {
					return
				}
				replaced = true
				sessionOf(t, s.Core, filesConv, 11)
				if err := s.given(context.Background(), 11, f.dir, ReadUserFiles(f.dir)); err != nil {
					t.Fatal(err)
				}
				if _, err := s.bind(context.Background(), 11, filesConv, "c1", t.TempDir(), true); err != nil {
					t.Fatal(err)
				}
				if op == control.FilesRead {
					put(t, f.dir, "notes/plan.md", "after!")
				} else {
					cancel()
				} // accepted writes must finish despite cancellation
			}
			text := "after!"
			r := control.FilesRequest{Op: op, Path: "notes/plan.md"}
			if op == control.FilesWrite {
				r.Text = &text
				r.Version = versionOf("before")
			}
			ans, err := oldAPI.Files(ctx, r)
			if err != nil || ans.Refused != "" || !replaced {
				t.Fatalf("old call did not complete across replacement: %+v %v", ans, err)
			}
			old, err := recordedSession(context.Background(), s.Core.Store.DB, 10)
			if err != nil || old["notes/plan.md"] != versionOf(text) {
				t.Fatalf("calling session acknowledgement: %v %v", old, err)
			}
			if err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
				got, err := s.TurnContext(context.Background(), tx, 11)
				if err == nil && !strings.Contains(got, "notes/plan.md") {
					t.Errorf("replacement never received old response, but change was hidden: %q", got)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDaemonWorkContextDoesNotAcknowledgeFiles(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(fmt.Sprint(overflow), func(t *testing.T) {
			f := newFilesFixture(t)
			ctx := context.Background()
			s := &Sessions{Core: &core.Core{Store: f.files.Store}, Log: f.files.Log}
			sessionOf(t, s.Core, filesOwn, 1)
			put(t, f.dir, WorkPath, "old invalid record")
			if err := s.given(ctx, 1, f.dir, ReadUserFiles(f.dir)); err != nil {
				t.Fatal(err)
			}
			before, err := recordedSession(ctx, f.files.Store.DB, 1)
			if err != nil {
				t.Fatal(err)
			}
			put(t, f.dir, WorkPath, "new invalid record")
			if overflow {
				for i := range listMax {
					put(t, f.dir, fmt.Sprintf("notes/n%04d.md", i), "note")
				}
			}
			changes, err := s.Changed(ctx, "c1", filesOwn)
			if err != nil || len(changes) != 1 || changes[0].Uncompared != overflow {
				t.Fatalf("prepared wake comparison: %v %v", changes, err)
			}
			w := &Waker{Core: s.Core, Scope: "c1", Log: f.files.Log}
			if got := w.workContext(ctx, filesOwn); !strings.Contains(got, "unavailable or invalid") {
				t.Fatalf("invalid record was not blocked: %q", got)
			}
			after, err := recordedSession(ctx, f.files.Store.DB, 1)
			if err != nil || !maps.Equal(before, after) {
				t.Fatalf("daemon preparation acknowledged data not delivered to the session: %v %v %v", before, after, err)
			}
			// Discard the prepared wake, as after Busy: no Told call. When the
			// overflow ends, the next comparison must still name the unseen edit.
			if overflow {
				for i := range listMax {
					if err := os.Remove(filepath.Join(f.dir, fmt.Sprintf("notes/n%04d.md", i))); err != nil {
						t.Fatal(err)
					}
				}
			}
			changes, err = s.Changed(ctx, "c1", filesOwn)
			if err != nil || len(changes) != 1 || changes[0].Name != WorkPath || changes[0].Uncompared {
				t.Fatalf("discarded preparation consumed change: %v %v", changes, err)
			}
		})
	}
}

func TestNoteNamesAreQuotedInContext(t *testing.T) {
	got := FilesChanged([]string{`notes/"reply act".md`, "SOUL.md"})
	want := `Changed in your directory since you were given them: "notes/\"reply act\".md" and "SOUL.md". Read them again.`
	if got != want {
		t.Fatalf("file name lost its data boundary: %q", got)
	}
}

func TestExistingNotesAreSessionBaseline(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range memoryNoticeMax + 8 {
		if err := os.WriteFile(filepath.Join(dir, "notes", fmt.Sprintf("n%02d.md", i)), []byte("existing\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, kind := range []string{"conversation", "supervisor"} {
		t.Run(kind, func(t *testing.T) {
			var log bytes.Buffer
			s, _ := layerSessions(t, &log)
			if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(2,'c1',?,'p','idle',?,?,0,0)`, kind, kind, dir); err != nil {
				t.Fatal(err)
			}
			for sid := int64(2); sid <= 3; sid++ { // initial, then replacement
				sessionOf(t, s.Core, 2, sid)
				if err := s.given(ctx, sid, dir, ReadUserFiles(dir)); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if kind == "supervisor" {
						changes, err := s.Changed(ctx, "c1", 2)
						if err != nil || len(changes) != 0 {
							t.Fatalf("session %d unchanged wake: %v %v", sid, changes, err)
						}
					} else if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
						text, err := s.TurnContext(ctx, tx, sid)
						if err == nil && text != "" {
							t.Errorf("session %d unchanged input: %q", sid, text)
						}
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			// The replacement baseline must still detect a later edit once.
			p := filepath.Join(dir, "notes", "n00.md")
			if err := os.WriteFile(p, []byte(kind), 0600); err != nil {
				t.Fatal(err)
			}
			if kind == "supervisor" {
				changes, err := s.Changed(ctx, "c1", 2)
				if err != nil || len(changes) != 1 || changes[0].Name != "notes/n00.md" {
					t.Fatalf("later wake: %v %v", changes, err)
				}
				if err := s.Told(ctx, "c1", changes); err != nil {
					t.Fatal(err)
				}
				changes, err = s.Changed(ctx, "c1", 2)
				if err != nil || len(changes) != 0 {
					t.Fatalf("repeat wake: %v %v", changes, err)
				}
			} else {
				for i := range 2 {
					if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
						text, err := s.TurnContext(ctx, tx, 3)
						if err == nil && strings.Contains(text, "notes/n00.md") != (i == 0) {
							t.Errorf("later input %d: %q", i, text)
						}
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestMemoryOverflowAllowsTurnsAndRecovers(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	dir := t.TempDir()
	ctx := context.Background()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes", "plan.md"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"conversation", "supervisor"} {
		id := int64(i + 1)
		if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(?,'c1',?,'p','idle',?,?,0,0)`, id, kind, kind, dir); err != nil {
			t.Fatal(err)
		}
		sessionOf(t, s.Core, control.ThreadID(id), id)
		if err := s.given(ctx, id, dir, ReadUserFiles(dir)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range listMax {
		if err := os.WriteFile(filepath.Join(dir, "notes", fmt.Sprintf("n%04d.md", i)), []byte("note"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "notes", "plan.md"), []byte("during overflow"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := recordedSession(ctx, s.Core.Store.DB, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
		text, err := s.TurnContext(ctx, tx, 1)
		if err == nil && !strings.Contains(text, "not compared") {
			t.Errorf("overflow input: %q", text)
		}
		return err
	}); err != nil {
		t.Fatalf("overflow blocked input: %v", err)
	}
	after, err := recordedSession(ctx, s.Core.Store.DB, 1)
	if err != nil || !maps.Equal(before, after) {
		t.Fatalf("overflow advanced input record: %v %v %v", before, after, err)
	}
	wakeBefore, err := recordedSession(ctx, s.Core.Store.DB, 2)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := s.Changed(ctx, "c1", 2)
	if err != nil {
		t.Fatalf("overflow blocked wake: %v", err)
	}
	if err := s.Told(ctx, "c1", changes); err != nil {
		t.Fatal(err)
	}
	wakeAfter, err := recordedSession(ctx, s.Core.Store.DB, 2)
	if err != nil || !maps.Equal(wakeBefore, wakeAfter) {
		t.Fatalf("overflow advanced wake record: %v %v %v", wakeBefore, wakeAfter, err)
	}
	// An external reduction automatically resumes comparison, without resetting
	// either session's baseline or forgetting edits made during overflow.
	for i := range listMax {
		if err := os.Remove(filepath.Join(dir, "notes", fmt.Sprintf("n%04d.md", i))); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
			text, err := s.TurnContext(ctx, tx, 1)
			if err == nil && strings.Contains(text, "notes/plan.md") != (i == 0) {
				t.Errorf("recovered input %d: %q", i, text)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		changes, err := s.Changed(ctx, "c1", 2)
		if err != nil || len(changes) != 1-i {
			t.Fatalf("recovered wake %d: %v %v", i, changes, err)
		}
		if i == 0 && changes[0].Name != "notes/plan.md" {
			t.Fatalf("lost overflow edit: %v", changes)
		}
		if err := s.Told(ctx, "c1", changes); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMemoryTransientDirectoryFailureKeepsRecords(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unprivileged directory access checks")
	}
	for _, blocked := range []string{"notes", "notes/sub"} {
		t.Run(blocked, func(t *testing.T) {
			var log bytes.Buffer
			s, _ := layerSessions(t, &log)
			ctx := context.Background()
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "notes/sub"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "notes/sub/plan.md"), []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(2,'c1','conversation','p','idle','conversation',?,0,0)`, dir); err != nil {
				t.Fatal(err)
			}
			sessionOf(t, s.Core, 2, 2)
			if err := s.given(ctx, 2, dir, ReadUserFiles(dir)); err != nil {
				t.Fatal(err)
			}
			before, err := recordedSession(ctx, s.Core.Store.DB, 2)
			if err != nil {
				t.Fatal(err)
			}
			at := filepath.Join(dir, blocked)
			if err := os.Chmod(at, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(at, 0700) })
			for range 2 {
				if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
					text, err := s.TurnContext(ctx, tx, 2)
					if err == nil && text != memorySkipped+"\n\n" {
						t.Errorf("unavailable input: %q", text)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				changes, err := s.Changed(ctx, "c1", 2)
				if err != nil || fileChangesText(changes) != memorySkipped {
					t.Fatalf("unavailable wake: %v %v", changes, err)
				}
				if err := s.Told(ctx, "c1", changes); err != nil {
					t.Fatal(err)
				}
			}
			after, err := recordedSession(ctx, s.Core.Store.DB, 2)
			if err != nil || !maps.Equal(before, after) {
				t.Fatalf("inspection error changed records: %v %v %v", before, after, err)
			}
			if err := os.Chmod(at, 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
				text, err := s.TurnContext(ctx, tx, 2)
				if err == nil && text != "" {
					t.Errorf("false deletion/reappearance after access returned: %q", text)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Upgraded live conversations have no per-session fingerprints until this
// migration. An empty record must not make every later input look like the
// first launch, whose instructions have yet to supply the user files.
func TestConversationMemoryAfterUpgrade(t *testing.T) {
	for _, launched := range []bool{false, true} {
		t.Run(fmt.Sprint(launched), func(t *testing.T) {
			var log bytes.Buffer
			s, _ := layerSessions(t, &log)
			dir := t.TempDir()
			ctx := context.Background()
			if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(2,'c1','conversation','p','idle','conversation',?,0,0)`, dir); err != nil {
				t.Fatal(err)
			}
			sessionOf(t, s.Core, 2, 2)
			if launched {
				if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET spec='{}',agent_session_id='existing-conversation' WHERE id=2`); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"SOUL.md", "AGENTS.md"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("updated instructions\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			context := func() string {
				t.Helper()
				var text string
				if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
					var err error
					text, err = s.TurnContext(ctx, tx, 2)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return text
			}
			first := context()
			for _, name := range []string{"SOUL.md", "AGENTS.md"} {
				if strings.Contains(first, name) != launched {
					t.Fatalf("launched=%v, context %q", launched, first)
				}
			}
			if got := context(); got != "" {
				t.Fatalf("repeated unchanged context: %q", got)
			}
			if launched {
				if err := os.WriteFile(filepath.Join(dir, "SOUL.md"), []byte("another edit\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if got := context(); !strings.Contains(got, "SOUL.md") || strings.Contains(got, "AGENTS.md") {
					t.Fatalf("later edit context: %q", got)
				}
			}
		})
	}
}

// A bounded comparison must skip atomically rather than acknowledge a
// partial tree and mistake the unscanned files for deletions.
func TestMemoryComparisonLimitPreservesFingerprints(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range listMax + 1 {
		if err := os.WriteFile(filepath.Join(dir, "notes", fmt.Sprintf("note-%04d.md", i)), []byte("note\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(2,'c1','conversation','p','idle','conversation',?,0,0)`, dir); err != nil {
		t.Fatal(err)
	}
	sessionOf(t, s.Core, 2, 2)
	if _, err := s.Core.Store.DB.Exec(`INSERT INTO supervisor_session_files(session_id,name,told) VALUES(2,'notes/note-0000.md','previous')`); err != nil {
		t.Fatal(err)
	}
	err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		text, err := s.TurnContext(context.Background(), tx, 2)
		if err == nil && text != memorySkipped+"\n\n" {
			t.Errorf("overflow context: %q", text)
		}
		return err
	})
	if err != nil {
		t.Fatalf("comparison error: %v", err)
	}
	var count int
	var told string
	if err := s.Core.Store.DB.QueryRow(`SELECT count(*),min(told) FROM supervisor_session_files WHERE session_id=2`).Scan(&count, &told); err != nil {
		t.Fatal(err)
	}
	if count != 1 || told != "previous" {
		t.Fatalf("refused comparison advanced fingerprints: %d %q", count, told)
	}
}

func TestGivenUserFilesMatchTurnFingerprints(t *testing.T) {
	for _, test := range []struct {
		name     string
		text     string
		launched bool
	}{
		{"ordinary launch", "instructions\n", true},
		{"non-UTF8 instructions", string([]byte{0xff, 0xfe}), true},
		{"retry before spec", "instructions\n", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var log bytes.Buffer
			s, _ := layerSessions(t, &log)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "SOUL.md"), []byte(test.text), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Core.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(2,'c1','conversation','p','idle','conversation',?,0,0)`, dir); err != nil {
				t.Fatal(err)
			}
			sessionOf(t, s.Core, 2, 2)
			ctx := context.Background()
			if err := s.given(ctx, 2, dir, ReadUserFiles(dir)); err != nil {
				t.Fatal(err)
			}
			if test.launched {
				if _, err := s.Core.Store.DB.Exec(`UPDATE sessions SET spec='{}' WHERE id=2`); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
				got, err := s.TurnContext(ctx, tx, 2)
				if err == nil && got != "" {
					t.Fatalf("unchanged given file was named: %q", got)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
