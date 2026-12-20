package store

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestConversationMarksMigrationPreservesExistingSession(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	i := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "conversation_marks" })
	if i < 0 {
		t.Fatal("missing conversation marks migration")
	}
	s, err := open(ctx, filepath.Join(root, File), migrations[:i])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','thread','owner','running',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,agent_session_id,state,first_input,created_at,updated_at) VALUES(1,1,'fake','existing-conversation','running','{"text":"kept input"}',1,1)`,
		`INSERT INTO turns(id,session_id,started_by,started_at) VALUES(1,1,'caller',1)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var conversation, input, key, toolKey, outside string
	if err := s.DB.QueryRow(`SELECT agent_session_id,first_input,outside_key,tool_key FROM sessions WHERE id=1`).Scan(&conversation, &input, &key, &toolKey); err != nil {
		t.Fatal(err)
	}
	if conversation != "existing-conversation" || input != `{"text":"kept input"}` || key != "" || toolKey != "" {
		t.Fatalf("existing session changed: %q %q %q %q", conversation, input, key, toolKey)
	}
	if err := s.DB.QueryRow(`SELECT outside FROM turns WHERE id=1`).Scan(&outside); err != nil || outside != "[]" {
		t.Fatalf("existing turn mark: %q, %v", outside, err)
	}
	if err := s.Update(ctx, func(tx *Tx) error {
		return MarkConversation(ctx, tx, 1, "", []control.OutsideText{{Kind: "message", ID: "source"}})
	}); err != nil {
		t.Fatal(err)
	}
	if marks, err := CurrentMarks(ctx, s.DB, 1); err != nil || len(marks) != 1 {
		t.Fatalf("upgraded conversation cannot retain provenance: %v, %v", marks, err)
	}
}

// OutsideLinePrefix is how the runner recognises an OutsideLine it wrote; the
// text stays inline in OutsideLine for the question catalog's source inventory.
func TestOutsideLineStartsWithPrefix(t *testing.T) {
	line := OutsideLine([]control.OutsideText{{Kind: "message", ID: "source"}})
	if !strings.HasPrefix(line, OutsideLinePrefix) {
		t.Fatalf("OutsideLine %q does not start with OutsideLinePrefix", line)
	}
}
