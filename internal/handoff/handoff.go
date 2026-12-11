// Package handoff composes the pointer handoff a thread's new conversation
// starts with when the thread moves to another agent. The new agent has
// none of the old conversation, so it gets a short text built from
// hataori's own records only: the thread's original order, its last final
// replies, the input its failed last turn did not answer, the open
// question, and the facts the caller knows about the
// work (branch, head commit, pull request, notes directory). It says that
// the agent can read the thread's full history when it needs details.
//
// No provider transcript or compacted summary is read. A confined thread's
// text is not handled here: switching refuses confined threads.
package handoff

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

// Facts are what the caller knows about the thread's work. Any of them may
// be empty, and an empty one is left out of the handoff.
type Facts struct {
	Branch      string // the workspace's branch
	Head        string // its head commit
	PullRequest string // the linked pull request, as a number or a link
	PRState     string // the pull request's state, such as open or merged
	Notes       string // the thread's notes directory
}

const (
	// Bytes is the most bytes a handoff has.
	Bytes = 8192
	// Replies is how many of the thread's last final replies it holds.
	Replies = 3

	orderBytes    = Bytes / 2 // the most of it the original order takes
	inputBytes    = Bytes / 4 // the most the last input, not answered, takes
	questionBytes = 1024      // the most the open question takes
	factBytes     = 256       // the most each of the caller's facts takes
)

// The fixed text around the facts.
const (
	start = "[This thread continues here on another agent. The earlier conversation is not there; what hataori recorded about the thread follows.]\n"
	// readHistory says that details can be read on demand.
	readHistory = "The thread's full history is kept by hataori: read it yourself when you need details that are not here, rather than asking for them again.\n"
	end         = "[End of the handoff.]\n"
	cut         = "\n[cut here; the whole text is in the thread's history]"
	cutLine     = " [cut]" // marks a cut fact, which stays one line
)

// Querier is what Compose reads from: the store's database or one of its
// transactions.
type Querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// notAside keeps the events of a thread that are not in an aside turn, as
// the runner's earlier context does: an aside is a side exchange, not the
// thread's work.
const notAside = `NOT EXISTS (SELECT 1 FROM turns u WHERE u.aside = 1 AND u.id =
	(SELECT json_extract(st.data, '$.turn') FROM events st WHERE st.thread_id = events.thread_id
	 AND st.kind = 'turn_started' AND st.pos <= events.pos ORDER BY st.pos DESC LIMIT 1))`

// Compose returns the handoff for thread, with the caller's facts; it is
// never longer than Bytes. The original order is kept, cut when it alone
// is long, and the oldest replies are dropped first when they do not fit.
func Compose(ctx context.Context, q Querier, thread control.ThreadID, f Facts) (string, error) {
	order, err := firstInput(ctx, q, thread)
	if err != nil {
		return "", err
	}
	replies, err := lastReplies(ctx, q, thread)
	if err != nil {
		return "", err
	}
	question, choices, err := openQuestion(ctx, q, thread)
	if err != nil {
		return "", err
	}
	input, err := lastInput(ctx, q, thread)
	if err != nil {
		return "", err
	}

	var head strings.Builder
	head.WriteString(start)
	if order != "" {
		head.WriteString("\nOriginal order:\n" + clip(order, orderBytes) + "\n")
	}
	var work []string
	for _, l := range []struct{ name, value string }{
		{"Branch", f.Branch},
		{"Head commit", f.Head},
		{"Pull request", pullRequest(f)},
		{"Notes directory", f.Notes},
	} {
		if v := oneLine(l.value); v != "" {
			work = append(work, l.name+": "+clipMarked(v, factBytes, cutLine)+"\n")
		}
	}
	if len(work) > 0 {
		head.WriteString("\n" + strings.Join(work, ""))
	}
	if question != "" {
		head.WriteString("\nOpen question, not answered yet:\n" + clip(question, questionBytes) + "\n")
		if len(choices) > 0 {
			head.WriteString(clipMarked("Choices: "+oneLine(strings.Join(choices, " / ")), questionBytes, cutLine) + "\n")
		}
	}
	tail := "\n" + readHistory + end

	// The caps above keep head and tail well within Bytes. The last input,
	// not answered, comes next: it is what the new agent was asked last, so
	// it is cut to what is left before any reply is kept. The replies get
	// what is left after it, newest first; the newest is cut to fit
	// when no reply fits whole, and older ones are dropped.
	room := Bytes - head.Len() - len(tail)
	const inputHeading = "\nLast input, not answered:\n"
	var last string
	if input != "" && room > len(inputHeading)+1 {
		if c := clip(input, min(inputBytes, room-len(inputHeading)-1)); c != "" {
			last = inputHeading + c + "\n"
			room -= len(last)
		}
	}
	const heading = "\nLast replies, oldest first:\n"
	var kept []string
	if len(replies) > 0 && room > len(heading) {
		room -= len(heading)
		for i, r := range replies {
			l := "---\n" + r + "\n"
			if len(l) > room {
				if c := clip(r, room-len("---\n\n")); i == 0 && c != "" {
					kept = append(kept, "---\n"+c+"\n")
				}
				break
			}
			kept = append(kept, l)
			room -= len(l)
		}
	}
	s := head.String()
	if len(kept) > 0 {
		slices.Reverse(kept)
		s += heading + strings.Join(kept, "")
	}
	return s + last + tail, nil
}

// firstInput returns the text of the thread's first input: its original
// order; "" when it has none.
func firstInput(ctx context.Context, q Querier, thread control.ThreadID) (string, error) {
	var data []byte
	err := q.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'input' AND `+notAside+`
		ORDER BY pos LIMIT 1`, int64(thread)).Scan(&data)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("handoff: the original order: %w", err)
	}
	var d struct {
		Text string `json:"text"`
	}
	json.Unmarshal(data, &d)
	return strings.TrimSpace(d.Text), nil
}

// lastInput returns the text of the thread's last input after its last
// final reply: what its failed last turn was asked and did not answer. It
// is "" when every input has a final reply after it, or when that input is
// the original order, which the handoff holds already.
func lastInput(ctx context.Context, q Querier, thread control.ThreadID) (string, error) {
	var data []byte
	err := q.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'input'
		AND trim(coalesce(json_extract(data, '$.text'), '')) != '' AND `+notAside+`
		AND pos > (SELECT min(pos) FROM events WHERE thread_id = ? AND kind = 'input' AND `+notAside+`)
		AND pos > coalesce((SELECT max(pos) FROM events WHERE thread_id = ? AND kind = 'text'
			AND json_extract(data, '$.final') AND trim(coalesce(json_extract(data, '$.text'), '')) != '' AND `+notAside+`), 0)
		ORDER BY pos DESC LIMIT 1`, int64(thread), int64(thread), int64(thread)).Scan(&data)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("handoff: the last input: %w", err)
	}
	var d struct {
		Text string `json:"text"`
	}
	json.Unmarshal(data, &d)
	return strings.TrimSpace(d.Text), nil
}

// lastReplies returns the texts of the thread's last Replies final
// replies, newest first.
func lastReplies(ctx context.Context, q Querier, thread control.ThreadID) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'text'
		AND json_extract(data, '$.final') AND trim(coalesce(json_extract(data, '$.text'), '')) != '' AND `+notAside+`
		ORDER BY pos DESC LIMIT ?`, int64(thread), Replies)
	if err != nil {
		return nil, fmt.Errorf("handoff: the last replies: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, fmt.Errorf("handoff: the last replies: %w", err)
		}
		var d struct {
			Text string `json:"text"`
		}
		json.Unmarshal(data, &d)
		out = append(out, strings.TrimSpace(d.Text))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("handoff: the last replies: %w", err)
	}
	return out, nil
}

// openQuestion returns the oldest open question of the thread's current
// session and its choices; "" when there is none. An approval request is
// not a question: it belongs to the old agent's tool call, which the new
// agent does not make.
func openQuestion(ctx context.Context, q Querier, thread control.ThreadID) (string, []string, error) {
	var question string
	var choices []byte
	err := q.QueryRowContext(ctx, `SELECT text, choices FROM requests
		WHERE session_id = (SELECT id FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1)
		AND state = 'open' AND approval = 0 AND trim(text) != '' ORDER BY id LIMIT 1`, int64(thread)).Scan(&question, &choices)
	if err == sql.ErrNoRows {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("handoff: the open question: %w", err)
	}
	var cs []string
	json.Unmarshal(choices, &cs)
	cs = slices.DeleteFunc(cs, func(c string) bool { return strings.TrimSpace(c) == "" })
	return strings.TrimSpace(question), cs, nil
}

// pullRequest is the pull request with its state, when there is one.
func pullRequest(f Facts) string {
	pr := oneLine(f.PullRequest)
	if pr == "" {
		return ""
	}
	if st := oneLine(f.PRState); st != "" {
		return pr + " (" + st + ")"
	}
	return pr
}

// oneLine is s trimmed, with its line breaks made spaces: a fact is one
// line of the handoff.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// clip returns s when it has at most max bytes, and otherwise its
// beginning, ending at a whole character, with the cut marked, in at most
// max bytes.
func clip(s string, max int) string { return clipMarked(s, max, cut) }

func clipMarked(s string, max int, cut string) string {
	if len(s) <= max {
		return s
	}
	n := max - len(cut)
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + cut
}
