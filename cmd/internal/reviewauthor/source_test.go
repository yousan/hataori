package reviewauthor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

func sourceFixture(t *testing.T) (string, *store.Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,repo,workspace,started_by,state,kind,created_at,updated_at)
		 VALUES(1,'private-scope','private-key','https://github.com/example/project','/private/workspace','private-person','idle','ordinary',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,model,state,created_at,updated_at)
		 VALUES(1,1,'claude-code','misleading-codex-model','asleep',1,1)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return root, s
}

func TestSourceUsesAllRecordedSessionsNotModelOrCurrentOnly(t *testing.T) {
	root, s := sourceFixture(t)
	ctx := context.Background()
	first, err := ReadSource(ctx, root, 1)
	if err != nil || first.Agent != "claude-code" {
		t.Fatalf("source=%+v err=%v", first, err)
	}
	if _, err := s.DB.Exec(`UPDATE sessions SET model='another-model',updated_at=2 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	same, err := ReadSource(ctx, root, 1)
	if err != nil || !reflect.DeepEqual(first, same) {
		t.Fatal("model or timing changed provenance")
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'claude-code','idle',2,2)`); err != nil {
		t.Fatal(err)
	}
	next, err := ReadSource(ctx, root, 1)
	if err != nil || next.Fingerprint == first.Fingerprint {
		t.Fatal("new session was not detected")
	}
	if _, err := s.DB.Exec(`UPDATE sessions SET agent='codex' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSource(ctx, root, 1); err != ErrSource {
		t.Fatalf("mixed provider accepted: %v", err)
	}
}

func TestSourceRefusesUnownedOrMissingMetadata(t *testing.T) {
	for name, q := range map[string]string{
		"foreign":            `UPDATE threads SET foreign_workspace=1`,
		"confined":           `UPDATE threads SET confined=1`,
		"other-kind":         `UPDATE threads SET kind='supervisor'`,
		"no-workspace":       `UPDATE threads SET workspace=''`,
		"relative-workspace": `UPDATE threads SET workspace='worker-controlled'`,
		"no-repo":            `UPDATE threads SET repo=''`,
		"no-sessions":        `DELETE FROM sessions`,
		"empty-agent":        `UPDATE sessions SET agent=''`,
		"unknown-agent":      `UPDATE sessions SET agent='unknown'`,
		"shared-workspace":   `INSERT INTO threads(id,scope,key,workspace,started_by,state,created_at,updated_at) VALUES(2,'private-scope','other-key','/private/workspace','private-person','idle',1,1)`,
	} {
		t.Run(name, func(t *testing.T) {
			root, s := sourceFixture(t)
			if _, err := s.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadSource(context.Background(), root, 1); err != ErrSource {
				t.Fatalf("accepted invalid metadata: %v", err)
			}
		})
	}
}

func TestSourceRefusesRemoteAndUnplacedThreads(t *testing.T) {
	for _, machine := range []any{"remote-test-machine", nil} {
		root, s := sourceFixture(t)
		if _, err := s.DB.Exec(`INSERT INTO machines(key,configured) VALUES('remote-test-machine',1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO threads(id,scope,key,repo,workspace,started_by,state,kind,machine,created_at,updated_at)
		 VALUES(2,'private-scope','other-key','https://github.com/example/project','/private/remote-workspace','private-person','idle','ordinary',?,1,1)`, machine); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO sessions(thread_id,agent,state,created_at,updated_at) VALUES(2,'claude-code','idle',1,1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSource(context.Background(), root, 2); err != ErrSource {
			t.Fatal("accepted a remote or unplaced thread")
		}
	}
}

func TestSourceCannotAccidentallyBecomePublicJSON(t *testing.T) {
	root, _ := sourceFixture(t)
	s, err := ReadSource(context.Background(), root, 1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil || string(b) != "{}" {
		t.Fatalf("private source serialized: %s, %v", b, err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if got := fmt.Sprintf(format, s); got != "private author source" {
			t.Fatal("private source formatting was not redacted")
		}
	}
}

func TestSourceMissingRootCreatesNothingAndDoesNotExposePaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private-missing")
	_, err := ReadSource(context.Background(), root, 1)
	if err != ErrSource || strings.Contains(err.Error(), root) {
		t.Fatalf("error=%v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("created root: %v", err)
	}
}
