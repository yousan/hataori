package supervisor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// NoticeTextMax bounds each stored notice's text in bytes, before formatting.
const NoticeTextMax = 4 << 10

// QueuedNotice is a person's message held for a later supervisor turn.
type QueuedNotice struct {
	ID        int64
	Person    string
	Time      time.Time
	Text      string
	Truncated bool
}

// Notices prepares notice acceptance and retrieval independently of turn
// delivery. Its caller must share acceptance's transaction with the taken
// lamp. It must not suppress ordinary input until turn delivery is wired.
type Notices struct {
	Core     *core.Core
	Prefixes map[string]string // literal scope prefixes; empty means off
}

// AcceptTx records an authorized notice in the current supervisor's own
// chat thread. It starts no turn, emits no event and spends no budget.
// A false result leaves normal message handling to the caller. A receipt
// is immutable: a redelivery or edit of an accepted message returns the
// original, even if the prefix has since changed or been disabled.
func (n *Notices) AcceptTx(ctx context.Context, tx *store.Tx, scope, client string, in surface.Inbound) (QueuedNotice, bool, error) {
	if n == nil || n.Core == nil || in.Author.Kind != surface.Person || in.Direct || in.Service ||
		in.Ref.ID == "" || in.Ref.Conv.Thread == "" {
		return QueuedNotice{}, false, nil
	}
	sc, exists := n.Core.Scopes[scope]
	if !exists || !sc.Enabled || sc.Owner != client || scope != in.Ref.Conv.Channel {
		return QueuedNotice{}, false, nil
	}
	person, known := n.Core.People.Resolve(people.Join(client, in.Author.ID))
	if !known || !n.Core.People.May(person, scope) {
		return QueuedNotice{}, false, nil
	}
	var notice QueuedNotice
	var ms int64
	err := tx.QueryRowContext(ctx, `SELECT id, person, received_at, text, truncated FROM supervisor_notices
		WHERE scope = ? AND client = ? AND channel = ? AND chat_thread = ? AND message = ?`,
		scope, client, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID).
		Scan(&notice.ID, &notice.Person, &ms, &notice.Text, &notice.Truncated)
	if err == nil {
		notice.Time = time.UnixMilli(ms)
		return notice, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return QueuedNotice{}, false, err
	}
	var thread int64
	// Match Core.SupervisorThread, including an older reopened thread.
	// Only the scope's original chat conversation qualifies, never a worker,
	// a supervisor conversation, a mirror, or a closed former supervisor.
	err = tx.QueryRowContext(ctx, `SELECT t.id FROM threads t JOIN links l ON l.thread_id = t.id
		WHERE t.scope = ? AND t.kind = 'supervisor' AND t.state NOT IN ('closed', 'removed')
		AND t.id = (SELECT id FROM threads WHERE scope = ? AND kind = 'supervisor'
			ORDER BY state IN ('closed', 'removed'), id DESC LIMIT 1)
		AND l.client = ? AND l.channel = ? AND l.thread = ? AND l.opened = 1`,
		scope, scope, client, in.Ref.Conv.Channel, in.Ref.Conv.Thread).Scan(&thread)
	if errors.Is(err, sql.ErrNoRows) {
		return QueuedNotice{}, false, nil
	}
	if err != nil {
		return QueuedNotice{}, false, err
	}
	prefix := n.Prefixes[scope]
	if prefix == "" || !strings.HasPrefix(strings.TrimLeftFunc(in.Text, unicode.IsSpace), prefix) {
		return QueuedNotice{}, false, nil
	}
	if !utf8.ValidString(in.Text) {
		return QueuedNotice{}, false, errors.New("notice: text is not UTF-8")
	}
	text, cut := in.Text, false
	if len(text) > NoticeTextMax {
		end := NoticeTextMax
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text, cut = text[:end], true
	}
	when := in.Time
	if when.IsZero() {
		when = time.Now()
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO supervisor_notices
		(scope, client, channel, chat_thread, message, thread_id, person, received_at, text, truncated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope, client, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID, thread, person, when.UnixMilli(), text, cut)
	if err != nil {
		return QueuedNotice{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return QueuedNotice{}, false, err
	}
	return QueuedNotice{ID: id, Person: person, Time: time.UnixMilli(when.UnixMilli()), Text: text, Truncated: cut}, true, nil
}

// PendingTx fetches the scope's notices in receipt order. Fetching does not
// consume them: the separately integrated delivery boundary must durably
// hand them to a new turn before it settles any receipt. A mid-turn Send
// is not that boundary.
func (n *Notices) PendingTx(ctx context.Context, tx *store.Tx, scope string) ([]QueuedNotice, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, person, received_at, text, truncated FROM supervisor_notices
		WHERE scope = ? AND given = 0 ORDER BY id`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notices []QueuedNotice
	for rows.Next() {
		var notice QueuedNotice
		var ms int64
		if err := rows.Scan(&notice.ID, &notice.Person, &ms, &notice.Text, &notice.Truncated); err != nil {
			return nil, err
		}
		notice.Time = time.UnixMilli(ms)
		notices = append(notices, notice)
	}
	return notices, rows.Err()
}

// Line keeps a notice on one physical line. Quoting preserves its text
// without letting an embedded newline impersonate another context line.
func (n QueuedNotice) Line() string {
	person := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, n.Person)
	line := fmt.Sprintf("hataori, notice from %s at %s: %q", person, n.Time.UTC().Format("2006-01-02 15:04:05 UTC"), n.Text)
	if n.Truncated {
		line += " [truncated to 4 KB]"
	}
	return line
}
