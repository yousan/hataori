// Package reviewauthor derives review routing from recorded session metadata.
// It is an owner-side command component, not a control API or forge capability.
package reviewauthor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/yousan/hataori/internal/store"
)

var ErrSource = errors.New("author provenance unavailable or ambiguous; retain existing review coverage")

// Source contains private instance metadata. Never serialize it into a public
// PR, log or receipt. Fingerprint is only for local change detection.
type Source struct {
	Repository  string   `json:"-"`
	Workspace   string   `json:"-"`
	Agent       string   `json:"-"`
	Fingerprint [32]byte `json:"-"`
}

// Format prevents incidental diagnostic formatting from disclosing metadata.
func (Source) Format(s fmt.State, verb rune) { _, _ = s.Write([]byte("private author source")) }

// ReadSource opens only the existing state database, read-only. It neither
// reads configuration nor connects to a daemon, migrates or writes state.
func ReadSource(ctx context.Context, root string, thread int64) (Source, error) {
	if root == "" || thread <= 0 {
		return Source{}, ErrSource
	}
	path, err := filepath.Abs(filepath.Join(root, store.File))
	if err != nil {
		return Source{}, ErrSource
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return Source{}, ErrSource
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	return readSource(ctx, db, thread)
}

func readSource(ctx context.Context, db *sql.DB, thread int64) (Source, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Source{}, ErrSource
	}
	defer tx.Rollback()
	var s Source
	var machine, kind string
	var confined, foreign bool
	err = tx.QueryRowContext(ctx, `SELECT repo,workspace,machine,kind,confined,foreign_workspace
		FROM threads WHERE id=?`, thread).Scan(&s.Repository, &s.Workspace, &machine, &kind, &confined, &foreign)
	if err != nil || machine != store.LocalMachine || kind != "ordinary" || confined || foreign || s.Repository == "" || !filepath.IsAbs(s.Workspace) {
		return Source{}, ErrSource
	}
	var shared bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM threads WHERE id<>? AND machine=? AND workspace=?)`,
		thread, store.LocalMachine, s.Workspace).Scan(&shared); err != nil || shared {
		return Source{}, ErrSource
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,agent FROM sessions WHERE thread_id=? ORDER BY id`, thread)
	if err != nil {
		return Source{}, ErrSource
	}
	type session struct {
		ID    int64
		Agent string
	}
	var history []session
	for rows.Next() {
		var v session
		if err := rows.Scan(&v.ID, &v.Agent); err != nil {
			rows.Close()
			return Source{}, ErrSource
		}
		if (v.Agent != "codex" && v.Agent != "claude-code") || len(history) > 0 && v.Agent != s.Agent {
			rows.Close()
			return Source{}, ErrSource
		}
		s.Agent = v.Agent
		history = append(history, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(history) == 0 {
		return Source{}, ErrSource
	}
	// All sessions count, including an earlier provider that is now asleep.
	// Model names, prompts, GitHub account names and PR text are never read.
	b, err := json.Marshal(struct {
		Thread                int64
		Repository, Workspace string
		History               []session
	}{thread, s.Repository, s.Workspace, history})
	if err != nil {
		return Source{}, ErrSource
	}
	s.Fingerprint = sha256.Sum256(b)
	if err := tx.Commit(); err != nil {
		return Source{}, ErrSource
	}
	return s, nil
}
