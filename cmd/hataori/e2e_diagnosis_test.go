package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// postFacts says, for a post of want that never came in conv, which step on
// the way there is missing: whether a thread is linked to conv, whether that
// thread has a session, whether a turn_started and a turn_ended were
// recorded for it, whether an outbox row holds the reply and in which state,
// and what the fake surface recorded as posted in conv. Each fact is yes, no
// or unknown, read from the instance's database and the surface's calls,
// never from log text. client is the front end's name of conv's surface.
func postFacts(db *sql.DB, client string, conv surface.Conversation, calls []fakesurface.Call, want string) string {
	var facts []string
	add := func(name, value string) { facts = append(facts, name+": "+value) }

	var thread int64
	linked := "unknown"
	switch err := db.QueryRow(`SELECT thread_id FROM links WHERE client = ? AND channel = ? AND thread = ?`,
		client, conv.Channel, conv.Thread).Scan(&thread); {
	case err == nil:
		linked = fmt.Sprintf("yes (#%d)", thread)
	case errors.Is(err, sql.ErrNoRows):
		linked = "no"
	}
	add("thread linked", linked)
	// count answers yes or no for the linked thread, unknown without one.
	count := func(q string, args ...any) string {
		if !strings.HasPrefix(linked, "yes") {
			return "unknown"
		}
		var n int
		if err := db.QueryRow(q, append([]any{thread}, args...)...).Scan(&n); err != nil {
			return "unknown"
		}
		if n > 0 {
			return "yes"
		}
		return "no"
	}
	add("session", count(`SELECT count(*) FROM sessions WHERE thread_id = ?`))
	for _, kind := range []string{"turn_started", "turn_ended"} {
		add(kind, count(`SELECT count(*) FROM events WHERE thread_id = ? AND kind = ?`, kind))
	}

	outbox := "unknown"
	if rows, err := db.Query(`SELECT state FROM chat_outbox WHERE client = ? AND channel = ? AND thread = ?
		AND json_extract(message, '$.text') = ? ORDER BY id`, client, conv.Channel, conv.Thread, want); err == nil {
		var states []string
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				states = append(states, s)
			}
		}
		if rows.Close() == nil && rows.Err() == nil {
			outbox = "no"
			if len(states) > 0 {
				outbox = "yes (" + strings.Join(states, ", ") + ")"
			}
		}
	}
	add("outbox row for the reply", outbox)

	var texts []string
	for _, c := range calls {
		if c.Op == fakesurface.OpPost {
			texts = append(texts, fmt.Sprintf("%q", cut(c.Message.Text, 40)))
		}
	}
	posted := "no"
	if len(texts) > 0 {
		posted = "yes (" + strings.Join(texts, ", ") + ")"
	}
	add("posts in the conversation", posted)
	return strings.Join(facts, "; ")
}

// cut returns s, cut to n runes with "…" when longer.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
