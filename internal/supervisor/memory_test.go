package supervisor

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// A bounded comparison must refuse atomically rather than acknowledge a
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
		_, err := s.TurnContext(context.Background(), tx, 2)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "too many notes to compare") {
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
