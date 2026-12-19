package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/version"
)

func TestReportDraftFieldsAndURL(t *testing.T) {
	beforeVersion, beforeRead := version.Version, version.ReadBuild
	t.Cleanup(func() { version.Version, version.ReadBuild = beforeVersion, beforeRead })
	version.Version = "1.2.3"
	version.ReadBuild = func() version.Build { return version.Build{Commit: strings.Repeat("a", 40), Modified: true} }
	f := Failure{Operation: "resume", From: "creating", At: time.Date(2026, 12, 1, 2, 0, 0, 0, time.FixedZone("east", 9*3600)), Reason: strings.Repeat("permission denied /private/file\n", 2000)}
	d := Build(f, agent.ReportIdentity{Name: "test-agent", Version: "1.2.3"}, testIssueURL)
	if len(d.URL) > MaxURL {
		t.Fatalf("URL has %d bytes", len(d.URL))
	}
	u, err := url.Parse(d.URL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.Path != "/yousan/hataori/issues/new" || u.Query().Get("body") != d.Markdown || u.Query().Get("title") != d.Title {
		t.Fatalf("incorrect issue URL: %s", d.URL)
	}
	if !strings.Contains(d.Markdown, "2026-11-30") || !strings.Contains(d.Markdown, version.Line()) {
		t.Fatalf("incorrect metadata: %s", d.Markdown)
	}
	var fields []string
	for _, line := range strings.Split(d.Markdown, "\n") {
		if strings.HasPrefix(line, "- ") {
			k, _, _ := strings.Cut(line, ":")
			fields = append(fields, k)
		}
	}
	if got := strings.Join(fields, ","); got != "- Hataori,- OS,- Architecture,- Agent adapter,- CLI version,- Operation,- State,- Date (UTC),- Failure reason" {
		t.Fatalf("unexpected fields: %s", got)
	}
	if strings.Contains(d.Markdown, "/private/") || strings.Contains(u.Query().Get("body"), "/private/") {
		t.Fatal("path escaped into draft")
	}
}

func reportStore(t *testing.T) *store.Store {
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
		`INSERT INTO threads(id,scope,key,title,repo,started_by,state,created_at,updated_at,workspace) VALUES(1,'scope-marker','key-marker','title-marker','https://repo-marker.invalid/private','user-marker','failed',1,1,'/workspace-marker')`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,first_input,spec) VALUES(1,1,'test-agent','failed',1,1,'conversation-marker','spec-marker')`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func stateEvent(t *testing.T, s *store.Store, data map[string]any) uint64 {
	t.Helper()
	b, _ := json.Marshal(data)
	var pos uint64
	err := s.Update(context.Background(), func(tx *store.Tx) (err error) {
		pos, err = tx.Append(context.Background(), control.Event{Thread: 1, Kind: control.EventKind("state"), Time: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Data: b})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pos
}

func TestReportLoadDoesNotReadConversation(t *testing.T) {
	s := reportStore(t)
	stateEvent(t, s, map[string]any{"session": 1, "from": "asleep", "to": "creating", "reason": "wake"})
	pos := stateEvent(t, s, map[string]any{"session": 1, "from": "creating", "to": "failed", "reason": "blocked at start", "detail": "conversation-marker /home/alice prompt-marker https://repo-marker.invalid", "trust": []string{"/trust-marker"}})
	d, gotPos, err := Load(context.Background(), s.DB, 1, func(n string) agent.ReportIdentity {
		if n != "test-agent" {
			t.Fatalf("name=%s", n)
		}
		return agent.ReportIdentity{Name: "test-agent"}
	}, testIssueURL)
	if err != nil || pos != gotPos {
		t.Fatalf("position=%d err=%v", gotPos, err)
	}
	if !strings.Contains(d.Markdown, "Operation: resume") || !strings.Contains(d.Markdown, "CLI version: unknown") {
		t.Fatalf("wrong metadata: %s", d.Markdown)
	}
	u, _ := url.Parse(d.URL)
	for _, text := range []string{d.Markdown, u.Query().Get("body"), u.Query().Get("title")} {
		if strings.Contains(text, "marker") || strings.Contains(text, "alice") {
			t.Fatalf("private content in draft: %s", text)
		}
	}
	for _, state := range []string{"creating", "idle", "asleep", "closed", "removed", "running", "waiting"} {
		if _, err := s.DB.Exec(`UPDATE threads SET state=? WHERE id=1`, state); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(context.Background(), s.DB, 1, nil, testIssueURL); !errors.Is(err, ErrNothing) {
			t.Fatalf("state=%s err=%v", state, err)
		}
	}
}

func TestReportRejectsStaleFailureAndMalformedMetadata(t *testing.T) {
	s := reportStore(t)
	stateEvent(t, s, map[string]any{"session": 1, "from": "creating", "to": "failed", "reason": "crashed"})
	if _, err := s.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'test-agent','failed',2,2)`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(context.Background(), s.DB, 1, nil, testIssueURL); !errors.Is(err, ErrNothing) {
		t.Fatalf("old failure accepted: %v", err)
	}
	d := Build(Failure{Operation: "operation-marker", From: "state-marker", Reason: "reason-marker"}, agent.ReportIdentity{Name: "https://agent-marker.invalid", Version: "version-marker"}, testIssueURL)
	if strings.Contains(d.Markdown, "marker") || strings.Contains(d.URL, "marker") {
		t.Fatal("untrusted metadata leaked")
	}
}

func testIssueURL(title, body string) string {
	return "https://github.com/yousan/hataori/issues/new?" + url.Values{"title": {title}, "body": {body}}.Encode()
}

func TestLoadFailureUsesExactHistoricalSession(t *testing.T) {
	s := reportStore(t)
	first := stateEvent(t, s, map[string]any{"session": 1, "from": "creating", "to": "failed", "reason": "crashed"})
	stateEvent(t, s, map[string]any{"session": 1, "from": "failed", "to": "idle", "reason": "recovered"})
	if _, err := s.DB.Exec(`UPDATE threads SET state='idle' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	d, pos, err := LoadFailure(context.Background(), s.DB, 1, first, nil, testIssueURL)
	if err != nil || pos != first || d.Reason != "crashed" {
		t.Fatalf("historical failure: %+v %d %v", d, pos, err)
	}
	if _, _, err := Load(context.Background(), s.DB, 1, nil, testIssueURL); err != ErrNothing {
		t.Fatalf("offline current-state semantics changed: %v", err)
	}
}

func TestLoadWithoutPlacementMetadata(t *testing.T) {
	for _, tc := range []struct{ machine, want string }{{"", "unknown"}, {"local", "1.2.3"}, {"worker", "unknown"}} {
		t.Run("machine="+tc.machine, func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, q := range []string{
				`CREATE TABLE threads(id INTEGER PRIMARY KEY,state TEXT)`,
				`CREATE TABLE sessions(id INTEGER PRIMARY KEY,thread_id INTEGER,agent TEXT,state TEXT)`,
				`CREATE TABLE events(pos INTEGER PRIMARY KEY,thread_id INTEGER,time INTEGER,kind TEXT,data TEXT)`,
				`INSERT INTO threads VALUES(1,'failed')`,
				`INSERT INTO sessions VALUES(1,1,'test-agent','failed')`,
				`INSERT INTO events VALUES(1,1,1,'state','{"session":1,"from":"creating","to":"failed","reason":"crashed"}')`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if tc.machine != "" {
				if _, err := db.Exec(`ALTER TABLE threads ADD COLUMN machine TEXT`); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`UPDATE threads SET machine=?`, tc.machine); err != nil {
					t.Fatal(err)
				}
			}
			identity := func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent", Version: "1.2.3"} }
			for _, pos := range []uint64{0, 1} {
				d, _, err := load(context.Background(), db, 1, pos, identity, testIssueURL)
				if err != nil || !strings.Contains(d.Markdown, "CLI version: "+tc.want+"\n") {
					t.Fatalf("legacy draft: %s (%v)", d.Markdown, err)
				}
			}
		})
	}
}
