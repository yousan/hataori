package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// reading is a supervisor connection's Thread (design, section 7.1, *Text
// by others*, rule 4): read_thread marks the reader's conversation before
// it gives anything of a marked turn. Each piece of text it gives (the
// title, an open request's text and choices, each message of the latest
// output) is attributed to the turn that produced it, from the durable
// events and turns of the thread read, never from its current conversation,
// and read through sequenceRetainedRead, whose record step commits the
// reader's mark. When recording fails, the read fails and gives none of it.
type reading struct {
	control.API
	store *store.Store
	// reader and key are the reading conversation: the caller's AsksIn
	// thread and its launch's key, nil for the thread's current one. A
	// connection of reader 0 (only the daemon's test hook issues one) is
	// bound to no conversation the text could enter, and reads as the
	// connection under it does.
	reader control.ThreadID
	key    *string
}

// outsideTurn is the kind of the source a read records: a marked turn,
// named "<thread>/<turn>".
const outsideTurn = "turn"

// recentSep is what the core puts between two messages of
// ThreadDetail.Recent.
const recentSep = "\n\n"

// errReadEvents refuses the events of a thread read: their text is not
// attributed to the turns that produced it, and read_thread asks for none.
var errReadEvents = fmt.Errorf("a supervisor's thread read gives no events: %w", control.ErrNotSupported)

// readItem is one piece of text of a thread read and where it goes back.
type readItem struct {
	kind  retainedReadKind
	text  string
	turn  int64 // the producing turn; 0 when it is not known
	marks bool  // the item's own record says outside text, whatever the turn's says
	set   func(string)
}

func (r *reading) Thread(ctx context.Context, id control.ThreadID, recent, events int) (control.ThreadDetail, error) {
	if r.reader == 0 {
		return r.API.Thread(ctx, id, recent, events)
	}
	if events > 0 {
		return control.ThreadDetail{}, errReadEvents
	}
	d, err := r.API.Thread(ctx, id, 0, 0)
	if err != nil {
		return d, err
	}
	// Text this read does not attribute is not given; read_thread shows
	// none of it. FailedStart.Detail and Trust, Cancelled[].Reason and
	// Refused[].Reason stay: they are the daemon's, a driver's or a plugin's
	// words, not the text of any turn.
	d.Last, d.Name = "", ""
	if d.FailedStart != nil {
		f := *d.FailedStart
		f.Text = ""
		d.FailedStart = &f
	}
	var items []readItem
	if d.Title != "" {
		// The title is made from the thread's first input, given in its
		// first turn, so that turn's mark is its provenance (the core's
		// TitleOutside reads the thread's own conversation, which only
		// ever has more marks than that turn, so it withholds at least as
		// much).
		first, err := r.firstTurn(ctx, id)
		if err != nil {
			return control.ThreadDetail{}, err
		}
		items = append(items, readItem{kind: retainedReadTitle, text: d.Title, turn: first, set: func(s string) { d.Title = s }})
	}
	d.Requests = slices.Clone(d.Requests)
	for i := range d.Requests {
		req := &d.Requests[i]
		if req.Text == "" && len(req.Choices) == 0 {
			continue
		}
		turn, marks, question, err := r.requestProducer(ctx, id, req.ID)
		if err != nil {
			return control.ThreadDetail{}, err
		}
		if req.Text != "" {
			kind := retainedReadRequest
			if question {
				kind = retainedReadQuestion
			}
			items = append(items, readItem{kind: kind, text: req.Text, turn: turn, marks: marks, set: func(s string) { req.Text = s }})
		}
		if !question {
			continue // Approve and Refuse are the daemon's words
		}
		req.Choices = slices.Clone(req.Choices)
		for j := range req.Choices {
			c := &req.Choices[j]
			items = append(items, readItem{kind: retainedReadChoice, text: c.Label, turn: turn, marks: marks, set: func(s string) { c.Label = s }})
		}
	}
	parts, err := r.recent(ctx, id, recent)
	if err != nil {
		return control.ThreadDetail{}, err
	}
	// Each slot starts as the text itself: the gate replaces the attributed
	// ones, and a part it cannot attribute is given as it is when the thread
	// has nothing marked.
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p.text
		items = append(items, readItem{kind: retainedReadOutput, text: p.text, turn: p.turn, set: func(s string) { out[i] = s }})
	}
	if err := r.gate(ctx, id, items); err != nil {
		return control.ThreadDetail{}, err
	}
	d.Recent = recentOf(out, recent)
	return d, nil
}

// gate gives items through sequenceRetainedRead. Items whose producing
// turn is not known (text from before turns were recorded) are given as
// they are only while the thread has no marked turn and no marked
// conversation; otherwise the read fails.
func (r *reading) gate(ctx context.Context, id control.ThreadID, items []readItem) error {
	outside := map[int64]bool{}
	var segments []retainedReadSegment
	var known []readItem
	unknown := false
	for _, it := range items {
		if it.turn <= 0 {
			unknown = true
			continue
		}
		marked, ok := outside[it.turn]
		if !ok {
			var err error
			if marked, err = r.turnMarked(ctx, id, it.turn); err != nil {
				return err
			}
			outside[it.turn] = marked
		}
		provenance := WakeClean
		if marked || it.marks {
			provenance = WakeOutside
		}
		segments = append(segments, retainedReadSegment{Kind: it.kind, Text: it.text,
			Sources: []retainedReadSource{{Origin: WakeOrigin{Thread: id, Turn: it.turn}, Provenance: provenance}}})
		known = append(known, it)
	}
	if unknown {
		marked, err := r.threadMarked(ctx, id)
		if err != nil {
			return err
		}
		if marked {
			return errRetainedRead
		}
	}
	recorded := map[WakeOrigin]bool{}
	texts, err := sequenceRetainedRead(ctx, segments, func(ctx context.Context, s retainedReadSource) error {
		if s.Provenance != WakeOutside || recorded[s.Origin] {
			return nil // a clean producer leaves nothing to record
		}
		if err := r.record(ctx, s.Origin); err != nil {
			return err
		}
		recorded[s.Origin] = true
		return nil
	}, func(_ context.Context, s retainedReadSegment) (string, error) {
		return s.Text, nil
	})
	if err != nil {
		return err
	}
	for i, it := range known {
		it.set(texts[i])
	}
	return nil
}

// record commits the reader's mark by the turn that produced what it is
// given.
func (r *reading) record(ctx context.Context, o WakeOrigin) error {
	source := control.OutsideText{Kind: outsideTurn, ID: fmt.Sprintf("%d/%d", o.Thread, o.Turn)}
	return r.store.Update(ctx, func(tx *store.Tx) error {
		return store.MarkBound(ctx, tx, r.reader, r.key, []control.OutsideText{source})
	})
}

// firstTurn is the thread's first turn, the one its first input, which its
// title is made from, was given in; 0 before it has one.
func (r *reading) firstTurn(ctx context.Context, id control.ThreadID) (int64, error) {
	var turn int64
	err := r.store.DB.QueryRowContext(ctx, `SELECT u.id FROM turns u JOIN sessions s ON s.id = u.session_id
		WHERE s.thread_id = ? ORDER BY u.id LIMIT 1`, int64(id)).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return turn, err
}

// requestProducer is the turn that made the open request handle shown in
// thread id: an agent's question (request), a conversation's interrupt
// request (approval_asked) or its proposal (proposal_made); marks is what
// the event itself says of the conversation's mark.
func (r *reading) requestProducer(ctx context.Context, id control.ThreadID, handle control.RequestID) (turn int64, marks, question bool, err error) {
	var (
		pos     int64
		kind    string
		session sql.NullInt64
		outside sql.NullString
	)
	err = r.store.DB.QueryRowContext(ctx, `SELECT pos, kind, json_extract(data, '$.session'), json_extract(data, '$.outside')
		FROM events WHERE thread_id = ? AND kind IN ('request', 'approval_asked', 'proposal_made') AND json_extract(data, '$.request') = ?
		ORDER BY pos LIMIT 1`, int64(id), string(handle)).Scan(&pos, &kind, &session, &outside)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, err
	}
	if outside.Valid {
		var sources []control.OutsideText
		if err := json.Unmarshal([]byte(outside.String), &sources); err != nil {
			return 0, false, false, err
		}
		marks = len(sources) > 0
	}
	if kind == "request" {
		turn, err = r.turnAt(ctx, id, pos, session.Int64)
		return turn, marks, true, err
	}
	// An approval's own turn field is the target's running turn, a turn of
	// another thread; its reason was written in the thread that asked, in
	// the turn open there, as a proposal's was.
	turn, err = r.turnAt(ctx, id, pos, 0)
	return turn, marks, false, err
}

// turnAt is the turn whose turn_started is the last one of the thread
// before pos, of session when it is not 0.
func (r *reading) turnAt(ctx context.Context, id control.ThreadID, pos, session int64) (int64, error) {
	var turn sql.NullInt64
	err := r.store.DB.QueryRowContext(ctx, `SELECT json_extract(data, '$.turn') FROM events
		WHERE thread_id = ? AND kind = 'turn_started' AND pos < ? AND (? = 0 OR json_extract(data, '$.session') = ?)
		ORDER BY pos DESC LIMIT 1`, int64(id), pos, session, session).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return turn.Int64, err
}

// turnMarked says whether the turn of thread id was marked. A turn that is
// not the thread's is an error.
func (r *reading) turnMarked(ctx context.Context, id control.ThreadID, turn int64) (bool, error) {
	var raw string
	err := r.store.DB.QueryRowContext(ctx, `SELECT u.outside FROM turns u JOIN sessions s ON s.id = u.session_id
		WHERE u.id = ? AND s.thread_id = ?`, turn, int64(id)).Scan(&raw)
	if err != nil {
		return false, fmt.Errorf("supervisor: the turn that produced a read: %w", err)
	}
	var sources []control.OutsideText
	if err := json.Unmarshal([]byte(raw), &sources); err != nil {
		return false, err
	}
	return len(sources) > 0, nil
}

// threadMarked says whether any turn of the thread was marked, or any
// conversation of it is, as the core does for text it cannot attribute
// (last_text_outside, docs/protocol.md): a conversation marked while no turn
// was open and then replaced still counts.
func (r *reading) threadMarked(ctx context.Context, id control.ThreadID) (bool, error) {
	var marked bool
	err := r.store.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM turns u JOIN sessions s ON s.id = u.session_id
		WHERE s.thread_id = ? AND coalesce(json_array_length(u.outside), 0) > 0)
		OR EXISTS (SELECT 1 FROM conversation_marks WHERE thread_id = ?)`, int64(id), int64(id)).Scan(&marked)
	return marked, err
}

type recentPart struct {
	text string
	turn int64
}

// recent is what the core's recentText joins for max bytes, oldest first,
// with the turn that produced each message: the last turn_started of its
// session before it.
func (r *reading) recent(ctx context.Context, id control.ThreadID, max int) ([]recentPart, error) {
	if max <= 0 {
		return nil, nil
	}
	rows, err := r.store.DB.QueryContext(ctx, `SELECT e.data, coalesce((SELECT json_extract(t.data, '$.turn') FROM events t
		WHERE t.thread_id = e.thread_id AND t.kind = 'turn_started' AND t.pos < e.pos
		AND json_extract(t.data, '$.session') = json_extract(e.data, '$.session') ORDER BY t.pos DESC LIMIT 1), 0)
		FROM events e WHERE e.thread_id = ? AND e.kind = 'text' ORDER BY e.pos DESC`, int64(id))
	if err != nil {
		return nil, fmt.Errorf("supervisor: recent output: %w", err)
	}
	defer rows.Close()
	var parts []recentPart
	n := 0
	for n < max && rows.Next() {
		var (
			data []byte
			p    recentPart
		)
		if err := rows.Scan(&data, &p.turn); err != nil {
			return nil, err
		}
		var e struct {
			Text string `json:"text"`
		}
		json.Unmarshal(data, &e)
		p.text = e.Text
		parts = append(parts, p)
		n += len(e.Text) + len(recentSep)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Reverse(parts)
	return parts, nil
}

// recentOf joins parts and cuts them to their last max bytes at the start
// of a character, as the core's recentText does.
func recentOf(parts []string, max int) string {
	s := strings.Join(parts, recentSep)
	if len(s) > max {
		i := len(s) - max
		for i < len(s) && !utf8.RuneStart(s[i]) {
			i++
		}
		s = s[i:]
	}
	return s
}
