package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// Register after remoteFixture so this runs before its worker/host cleanup.
// Read only bounded, allowlisted records from this disposable fake fixture;
// do not query the worker or change the uncertain operation while diagnosing it.
func retainReplacementEvidence1097(t *testing.T, f *fixture) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() || testing.Verbose() {
			dumpReplacementEvidence1097(t, f)
		}
	})
}

func dumpReplacementEvidence1097(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`SELECT id,thread_id,state,launch,agent_session_id,io_error FROM sessions ORDER BY id LIMIT 8`,
		`SELECT session_id,run,workspace,phase,previous_run FROM session_machine_runs ORDER BY session_id LIMIT 8`,
		`SELECT session_id,run,operation,key,state FROM session_machine_actions ORDER BY id LIMIT 32`,
	} {
		rows, err := f.st.DB.QueryContext(ctx, q)
		if err != nil {
			t.Logf("replacement1097 main query: %v", err)
			continue
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(values))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Logf("replacement1097 main row: %v", err)
				break
			}
			t.Logf("replacement1097 main %v: %v", columns, values)
		}
		if err := rows.Err(); err != nil {
			t.Logf("replacement1097 main rows: %v", err)
		}
		rows.Close()
	}
	workerRoot := f.run.Remotes["build"].Root
	root, err := os.OpenRoot(workerRoot)
	if err != nil {
		t.Logf("replacement1097 fixture root: %v", err)
		return
	}
	defer root.Close()
	b, err := replacementFile1097(root, "state/worker/journal.json", 1<<20)
	if err != nil {
		t.Logf("replacement1097 journal: %v", err)
		return
	}
	var journal struct {
		Runs map[string]struct {
			Target    workerproto.Target `json:"target"`
			State     string             `json:"state"`
			Identity  string             `json:"identity"`
			Workspace string             `json:"workspace"`
		} `json:"runs"`
		Receipts map[string]struct {
			Request workerproto.Message `json:"request"`
			Receipt workerproto.Receipt `json:"receipt"`
		} `json:"receipts"`
		Workspaces map[string]struct {
			Target workerproto.Target `json:"target"`
			Handle string             `json:"handle"`
			State  string             `json:"state"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(b, &journal); err != nil {
		t.Logf("replacement1097 journal decode: %v", err)
		return
	}
	keys := make([]string, 0, len(journal.Runs))
	for key := range journal.Runs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if i == 8 {
			t.Log("replacement1097 further runs omitted")
			break
		}
		run := journal.Runs[key]
		t.Logf("replacement1097 worker run: %+v", run)
		// A journal key is diagnostic text, never authority to read a path.
		if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
			continue
		}
		for _, name := range []string{host.StatusFile, host.EventsFile, host.StderrLog} {
			data, err := replacementFile1097(root, filepath.Join("state/sessions", key, name), 8192)
			text := strings.ReplaceAll(string(data), workerRoot, "<fixture-worker>")
			text = strings.ReplaceAll(text, f.root, "<fixture-main>")
			t.Logf("replacement1097 worker %s %s: %s (read error: %v)", run.Target.Session, name, text, err)
		}
	}
	keys = keys[:0]
	for key := range journal.Receipts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if i == 32 {
			t.Log("replacement1097 further receipts omitted")
			break
		}
		rec := journal.Receipts[key]
		t.Logf("replacement1097 worker receipt target=%+v op=%s key=%s state=%s refusal=%+v", rec.Request.Target, rec.Request.Op, rec.Request.Key, rec.Receipt.State, rec.Receipt.Refusal)
	}
	keys = keys[:0]
	for key := range journal.Workspaces {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if i == 8 {
			t.Log("replacement1097 further workspaces omitted")
			break
		}
		workspace := journal.Workspaces[key]
		t.Logf("replacement1097 worker workspace: %+v", workspace)
	}
}

func replacementFile1097(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("record is not a regular file: %v", err)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return b[:limit], fmt.Errorf("record exceeds %d-byte diagnostic limit", limit)
	}
	return b, err
}

func preserveReplacementWorkspace1097(t *testing.T, workerRoot, dir string) func() {
	t.Helper()
	rel, err := filepath.Rel(workerRoot, dir)
	if err != nil || filepath.Dir(rel) != "workspaces" {
		t.Fatalf("replacement workspace is outside disposable worker: %v", err)
	}
	root, err := os.OpenRoot(workerRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	before, err := root.Lstat(rel)
	if err != nil || !before.IsDir() {
		t.Fatalf("disposable workspace is not a directory: %v", err)
	}
	name := filepath.Join(rel, "replacement-1097-untracked-work")
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	const contents = "replacement must retain the only copy of this work\n"
	_, err = io.WriteString(f, contents)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write workspace preservation proof: %v %v", err, closeErr)
	}
	check := func() {
		t.Helper()
		after, err := root.Lstat(rel)
		if err != nil || !os.SameFile(before, after) {
			t.Errorf("replacement changed workspace identity: %v", err)
		}
		b, err := root.ReadFile(name)
		if err != nil || string(b) != contents {
			t.Errorf("replacement lost untracked workspace data: %q %v", b, err)
		}
	}
	t.Cleanup(check) // LIFO: prove preservation before closing root or fixture cleanup.
	return check
}
