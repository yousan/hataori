package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

const streamActivityPart = 1 << 25
const activityInterval = time.Minute
const activityHeaderReserve = 512

// Persisted with every chunk row, in the same transaction as its delivery
// identity. It contains positions and budgets, never an additional text copy.
type activityCheckpoint struct {
	Start    uint64           `json:"start"`
	Thread   control.ThreadID `json:"thread"`
	Session  int64            `json:"session"`
	Turn     int64            `json:"turn"`
	Through  uint64           `json:"through"`
	Sequence int              `json:"sequence"`
	Used     int              `json:"used"`
	At       time.Time        `json:"at"`
	Limited  bool             `json:"limited,omitempty"`
}

type activityStream struct {
	activityCheckpoint
	scope   string
	from    uint64
	through uint64
	pending string // bounded by the remaining per-turn streaming byte budget
}

func newActivityStream(e control.Event) *activityStream {
	var d struct{ Session, Turn int64 }
	if e.Kind != "turn_started" || json.Unmarshal(e.Data, &d) != nil || d.Session == 0 || d.Turn == 0 {
		return nil
	}
	return &activityStream{activityCheckpoint: activityCheckpoint{Start: e.Pos, Thread: e.Thread, Session: d.Session, Turn: d.Turn, Through: e.Pos, At: e.Time}, scope: e.Scope}
}

func (f *FrontEnd) restoreActivity(ctx context.Context, r *reader, thread control.ThreadID, scope string, until uint64) {
	if f.progressMode(scope) != activity.Streaming {
		return
	}
	sv, err := f.svThread(ctx, r, thread)
	if err != nil || sv.sv {
		return
	}
	if r.activity == nil {
		r.activity = map[control.ThreadID]*activityStream{}
	}
	r.activity[thread] = f.resumeActivity(ctx, r, thread, scope, until)
}

// take reads only the event already authorized for this front end. Names
// without visible detail never create an incremental file or exhaust its cap.
func (s *activityStream) take(e control.Event) {
	if e.Thread != s.Thread || e.Pos <= s.Through || s.Limited {
		return
	}
	switch e.Kind {
	case "tool_started", "tool_ended", "subagent_started", "subagent_ended":
	default:
		return
	}
	var d struct {
		Session                          int64
		ID, Tool, Name, Parent, Activity string
	}
	if json.Unmarshal(e.Data, &d) != nil || d.Session != s.Session || d.Activity == "" {
		return
	}
	if d.Tool == "" {
		d.Tool = d.Name
	}
	entry := fmt.Sprintf("event %d | %s | id=%s | tool=%s | parent=%s\n%s\n\n", e.Pos, e.Kind, activity.Text(d.ID), activity.Text(d.Tool), activity.Text(d.Parent), activity.Text(d.Activity))
	entry = activity.Limit(entry, activity.MaxEntry)
	remaining := maxTurnActivity - s.Used - activityHeaderReserve
	if remaining < len(activity.Marker) {
		return
	}
	if s.pending == "" {
		s.from = e.Pos
	}
	combined := s.pending + entry
	s.pending = activity.Limit(combined, remaining)
	s.through = e.Pos
	s.Limited = len(combined) > remaining // conservative once the budget is exhausted
}

// resumeActivity restores only the open turn's unpublished suffix. Accepted
// chunks (including pending/dropped ones) keep their sequence and immutable
// outbox keys; ticks never query the event log.
func (f *FrontEnd) resumeActivity(ctx context.Context, r *reader, thread control.ThreadID, scope string, until uint64) *activityStream {
	q := r.quiet[thread]
	if q == nil || q.turn == 0 || until < q.turn {
		return nil
	}
	var s *activityStream
	after := q.turn - 1
	cp, err := f.savedActivity(ctx, q.turn, thread)
	if err != nil {
		return nil
	}
	if cp != nil {
		s = &activityStream{activityCheckpoint: *cp, scope: scope}
		after = cp.Through
	}
	if after >= until {
		return s
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	evs, err := r.api.Events(ctx, control.Filter{Thread: thread}, after)
	if err != nil {
		return nil
	}
	defer stopEvents(cancel, evs)
	for e := range evs {
		if e.Kind == control.CaughtUp || e.Pos > until {
			return s
		}
		if e.Thread != thread {
			return nil
		}
		if s == nil {
			if e.Pos != q.turn {
				return nil
			}
			s = newActivityStream(e)
			if s == nil {
				return nil
			}
			s.scope = scope
		} else if e.Kind == "turn_started" || e.Kind == "turn_ended" {
			return nil
		} else {
			s.take(e)
		}
		if e.Pos == until {
			return s
		}
	}
	return nil
}

func (f *FrontEnd) savedActivity(ctx context.Context, start uint64, thread control.ThreadID) (*activityCheckpoint, error) {
	var raw []byte
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT message FROM chat_outbox
		WHERE client=? AND event>=? AND part>=? AND part<? AND json_extract(message,'$.activity.start')=?
		ORDER BY event DESC, part DESC LIMIT 1`, f.Name, start, streamActivityPart, streamActivityPart+maxActivityFiles, start).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m message
	if json.Unmarshal(raw, &m) != nil || m.Activity == nil {
		return nil, fmt.Errorf("activity: invalid checkpoint")
	}
	cp := m.Activity
	if cp.Start != start || cp.Thread != thread || cp.Session == 0 || cp.Turn == 0 || cp.Used < 0 || cp.Used > maxTurnActivity || cp.Through < cp.Start || cp.Sequence < 1 {
		return nil, fmt.Errorf("activity: inconsistent checkpoint")
	}
	return cp, nil
}

// streamEvent runs before track removes the ended turn. An absent entry is
// initialized once per observed turn; disabled/rejected recovery is also cached.
func (f *FrontEnd) streamEvent(ctx context.Context, r *reader, e control.Event, conv surface.Conversation) []Row {
	if r.activity == nil {
		r.activity = map[control.ThreadID]*activityStream{}
	}
	if f.progressMode(e.Scope) != activity.Streaming {
		delete(r.activity, e.Thread)
		return nil
	}
	sv, err := f.svThread(ctx, r, e.Thread)
	if err != nil || sv.sv {
		delete(r.activity, e.Thread)
		return nil
	}
	if e.Kind == "turn_started" {
		s := newActivityStream(e)
		cp, err := f.savedActivity(ctx, e.Pos, e.Thread)
		if err != nil || cp != nil && (s == nil || cp.Session != s.Session || cp.Turn != s.Turn) {
			s = nil
		} else if cp != nil {
			s.activityCheckpoint = *cp
		}
		r.activity[e.Thread] = s
	}
	s, ok := r.activity[e.Thread]
	if !ok {
		s = f.resumeActivity(ctx, r, e.Thread, e.Scope, e.Pos-1)
		r.activity[e.Thread] = s
	}
	if s == nil {
		return nil
	}
	if e.Kind == "turn_ended" {
		defer delete(r.activity, e.Thread)
		var d struct {
			Session, Turn int64
			Outcome       string
		}
		if json.Unmarshal(e.Data, &d) != nil || d.Session != s.Session || d.Turn != s.Turn || (d.Outcome != "completion" && d.Outcome != "failure") {
			return nil
		}
		return f.streamRows(ctx, s, conv, f.now(), true)
	}
	s.take(e)
	return nil
}

func (f *FrontEnd) streamTick(ctx context.Context, r *reader, now time.Time) []Row {
	var rows []Row
	for thread, s := range r.activity {
		if s == nil || f.progressMode(s.scope) != activity.Streaming {
			continue
		}
		convs, err := f.convsOf(ctx, thread)
		if err != nil || len(convs) == 0 {
			delete(r.activity, thread)
			continue
		}
		sv, err := f.svThread(ctx, r, thread)
		if err != nil || sv.sv {
			delete(r.activity, thread)
			continue
		}
		rows = append(rows, everyLink(f.streamRows(ctx, s, convs[0], now, false), convs)...)
	}
	return rows
}

func (f *FrontEnd) streamRows(ctx context.Context, s *activityStream, conv surface.Conversation, now time.Time, terminal bool) []Row {
	if s.pending == "" || (!terminal && now.Sub(s.At) < activityInterval) {
		return nil
	}
	if !terminal {
		var n int
		// At most one outstanding batch per open turn, across all its links.
		if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_outbox WHERE client=? AND event>=? AND part>=? AND part<? AND state='pending' AND json_extract(message,'$.activity.start')=?`, f.Name, s.Start, streamActivityPart, streamActivityPart+maxActivityFiles, s.Start).Scan(&n); err != nil || n > 0 {
			return nil
		}
	}
	cp := s.activityCheckpoint
	cp.Sequence++
	cp.Through, cp.At = s.through, now
	header := fmt.Sprintf("Incremental activity / thread %d / session %d / turn %d / update %d / events %d-%d\nFinal consolidated progress.txt follows when the turn ends.\n\n", s.Thread, s.Session, s.Turn, cp.Sequence, s.from, s.through)
	text := activity.Limit(header+s.pending, maxTurnActivity-s.Used)
	if s.Used+len(text) > maxTurnActivity-2*activityHeaderReserve && !s.Limited {
		text = activity.Limit(text+activity.Marker, maxTurnActivity-s.Used)
		cp.Limited = true
	}
	parts := activityParts(text, f.Driver.Limits().MaxFileBytes)
	if len(parts) == 0 || f.FileDir == "" {
		return nil
	}
	dir := filepath.Join(f.FileDir, fmt.Sprint(s.through), "activity")
	if os.MkdirAll(dir, 0o700) != nil {
		return nil
	}
	var files []surface.File
	var actual strings.Builder
	for i, part := range parts {
		name := fmt.Sprintf("progress-turn-%d-update-%04d-events-%d-%d-%02d-of-%02d.txt", s.Turn, cp.Sequence, s.from, s.through, i+1, len(parts))
		if retainActivity(dir, name, part) != nil {
			return nil
		}
		files = append(files, surface.File{Name: name, Path: filepath.Join(dir, name)})
		actual.WriteString(part)
	}
	cp.Used += actual.Len()
	per := f.Driver.Limits().MaxFiles
	if per <= 0 {
		per = 1
	}
	var rows []Row
	for i := 0; i < len(files); i += per {
		rows = append(rows, Row{Event: s.through, From: s.from, Part: streamActivityPart + len(rows), Conv: conv, Decoration: true, activity: &cp, Message: surface.Message{Files: files[i:min(i+per, len(files))], Quiet: true}})
	}
	s.activityCheckpoint = cp
	s.pending, s.from, s.through = "", 0, 0
	return rows
}
