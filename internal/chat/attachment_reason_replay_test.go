package chat

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The incoming attachment reasons below come back from the attachment
// ledger after the store is closed and opened again, and are then shown in
// each scope's language. Joining the two, replayed ReasonCode and Reason
// into attachmentReasonText, is done only in these tests: they do not claim
// that a front end already shows replayed reasons this way.

// replayLedger is a disposable store with one thread and session, and an
// attachment manager reading through the chat tests' fake attachment driver.
type replayLedger struct {
	root    string
	store   *store.Store
	manager *attachments.Manager
	source  *attachmentDriver
}

func openReplayLedger(t *testing.T, root string, source *attachmentDriver) *replayLedger {
	t.Helper()
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &replayLedger{root: root, store: st, source: source, manager: &attachments.Manager{
		Root: root, Store: st, Driver: func(string) surface.Driver { return source },
	}}
}

func newReplayLedger(t *testing.T) *replayLedger {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	// Text that sniffs as text: a .txt name is delivered, a .png name is
	// skipped because its type does not match.
	l := openReplayLedger(t, root, &attachmentDriver{Driver: fake.New(), data: []byte("plain words, not a picture")})
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','k','owner','idle',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','idle',0,0)`,
	} {
		if _, err := l.store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// reopen closes the store and opens it again on the same files, with a
// source that fails the test if a recorded attachment is fetched again.
func (l *replayLedger) reopen(t *testing.T) *replayLedger {
	t.Helper()
	if err := l.store.Close(); err != nil {
		t.Fatal(err)
	}
	return openReplayLedger(t, l.root, &attachmentDriver{Driver: fake.New()})
}

// replay resolves message's files again, which reads them from the ledger.
func (l *replayLedger) replay(t *testing.T, message string, files ...control.IncomingFile) []control.InputFile {
	t.Helper()
	out, err := l.manager.Resolve(context.Background(), 1, "chat", message, files)
	if err != nil {
		t.Fatal(err)
	}
	if l.source.calls != 0 {
		t.Fatalf("%s: a recorded attachment was fetched again", message)
	}
	return out
}

// ledgerReasons returns every reason and code the ledger holds, by message.
func (l *replayLedger) ledgerReasons(t *testing.T) map[string][2]string {
	t.Helper()
	rows, err := l.store.DB.Query(`SELECT message, ordinal, reason, reason_code FROM input_attachments`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][2]string{}
	for rows.Next() {
		var message, reason, code string
		var ordinal int
		if err := rows.Scan(&message, &ordinal, &reason, &code); err != nil {
			t.Fatal(err)
		}
		got[message+"/"+strconv.Itoa(ordinal)] = [2]string{reason, code}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// replayScopes are two front ends, each with one scope whose own language
// differs from its instance's, so the language comes from the scope.
func replayScopes() map[string]*FrontEnd {
	return map[string]*FrontEnd{
		"en": {Language: "ja", Scopes: map[string]Scope{"c-en": {Enabled: true, Language: "en"}}},
		"ja": {Language: "en", Scopes: map[string]Scope{"c-ja": {Enabled: true, Language: "ja"}}},
	}
}

// showReplayed renders a replayed file's retained reason in the language
// that scope's front end selects for it.
func showReplayed(t *testing.T, fe *FrontEnd, scope string, file control.InputFile) string {
	t.Helper()
	language, err := fe.ScopeLanguage(scope)
	if err != nil {
		t.Fatal(err)
	}
	text, err := attachmentReasonText(file.ReasonCode, language, file.Reason)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// A file skipped with a known code is replayed after reopening with that
// code and its English reason, and the same replayed reason is shown in
// each scope's language. A delivered file of the same message replays with
// no reason. Showing it writes nothing back to the ledger.
//
// Dropping reason_code from the ledger, or rendering without dispatching on
// the code, shows the English reason in the Japanese scope and fails here.
func TestReplayedSkipCodeShownInScopeLanguage2692(t *testing.T) {
	l := newReplayLedger(t)
	files := []control.IncomingFile{{Name: "notes.txt", URL: "a"}, {Name: "image.png", URL: "b"}}
	first, err := l.manager.Resolve(context.Background(), 1, "chat", "m-skip", files)
	if err != nil {
		t.Fatal(err)
	}
	if first[1].ReasonCode != control.SkipTypeMismatch || first[0].Path == "" {
		t.Fatalf("fixture did not skip the picture only: %+v", first)
	}
	before := l.ledgerReasons(t)

	l = l.reopen(t)
	out := l.replay(t, "m-skip", files...)
	delivered, skipped := out[0], out[1]
	if delivered.Path == "" || delivered.Reason != "" || delivered.ReasonCode != "" {
		t.Errorf("delivered file replayed with a skip reason: %+v", delivered)
	}
	if skipped.Path != "" || skipped.ReasonCode != control.SkipTypeMismatch || skipped.Reason != "file type does not match its name" {
		t.Fatalf("skipped file replayed as %+v, want code %s and its English reason", skipped, control.SkipTypeMismatch)
	}

	retained := skipped
	scopes := replayScopes()
	for _, c := range []struct{ language, scope, want string }{
		{"en", "c-en", "file type does not match its name"},
		{"ja", "c-ja", "ファイルの種類が名前と一致しません"},
	} {
		if got := showReplayed(t, scopes[c.language], c.scope, skipped); got != c.want {
			t.Errorf("%s scope: got %q, want %q", c.language, got, c.want)
		}
	}
	if skipped != retained {
		t.Errorf("rendering changed the replayed reason: %+v, was %+v", skipped, retained)
	}
	if after := l.ledgerReasons(t); len(after) != len(before) || after["m-skip/1"] != before["m-skip/1"] || after["m-skip/0"] != before["m-skip/0"] {
		t.Errorf("ledger changed by rendering: %v, was %v", after, before)
	}
	if again := l.replay(t, "m-skip", files...); again[1] != retained {
		t.Errorf("second replay: %+v, want %+v", again[1], retained)
	}
}

// A row recorded before codes replays its English words with no code, and
// they are shown as they are in both scopes. A row with a code this version
// does not know replays that code, and both scopes show their generic
// reason, never the code or the backend's words.
func TestReplayedLegacyAndUnknownReasons2692(t *testing.T) {
	l := newReplayLedger(t)
	const (
		legacy  = "copy expired at session storage limit"
		unknown = "attachmentreason.skip.from_a_newer_daemon"
		marker  = "backend-marker: open /srv/blob/7f3a: EIO"
	)
	for _, q := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO input_attachments(session_id,message,ordinal,name,reason) VALUES(1,'m-legacy',0,'x',?)`, []any{legacy}},
		{`INSERT INTO input_attachments(session_id,message,ordinal,name,reason,reason_code) VALUES(1,'m-unknown',0,'x',?,?)`, []any{marker, unknown}},
	} {
		if _, err := l.store.DB.Exec(q.query, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	before := l.ledgerReasons(t)

	l = l.reopen(t)
	file := control.IncomingFile{Name: "x", URL: "x"}
	old := l.replay(t, "m-legacy", file)[0]
	if old.ReasonCode != "" || old.Reason != legacy {
		t.Fatalf("legacy row replayed as %+v", old)
	}
	newer := l.replay(t, "m-unknown", file)[0]
	if newer.ReasonCode != unknown || newer.Reason != marker {
		t.Fatalf("unknown-code row replayed as %+v", newer)
	}

	scopes := replayScopes()
	for _, c := range []struct{ language, scope, generic string }{
		{"en", "c-en", "the attachment could not be used"},
		{"ja", "c-ja", "添付ファイルを利用できませんでした"},
	} {
		fe := scopes[c.language]
		if got := showReplayed(t, fe, c.scope, old); got != legacy {
			t.Errorf("%s scope, legacy: got %q, want the English words %q", c.language, got, legacy)
		}
		got := showReplayed(t, fe, c.scope, newer)
		if got != c.generic {
			t.Errorf("%s scope, unknown code: got %q, want %q", c.language, got, c.generic)
		}
		if strings.Contains(got, "backend") || strings.Contains(got, "/srv") || strings.Contains(got, "from_a_newer") {
			t.Errorf("%s scope, unknown code shows its input: %q", c.language, got)
		}
	}
	if after := l.ledgerReasons(t); len(after) != len(before) || after["m-legacy/0"] != before["m-legacy/0"] || after["m-unknown/0"] != before["m-unknown/0"] {
		t.Errorf("ledger changed by rendering: %v, was %v", after, before)
	}
}
