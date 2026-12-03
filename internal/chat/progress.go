package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

const (
	linePart   = 1 << 30
	deletePart = -1 // reserved for previously queued progress-line deletes
)

// quiet is the reconstructible presentation state of one turn. The name is
// retained for the activity reader, which also uses its turn boundary.
type quiet struct {
	anchor, turn uint64
	since        time.Time
	tools        []tool
	steps        int
	plan         string
}
type tool struct {
	id, name, activity, parent string
	since                      time.Time
}

func (f *FrontEnd) editEvery() time.Duration { return 5 * time.Second }
func (f *FrontEnd) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (r *reader) track(e control.Event) []Row {
	var d struct{ ID, Tool, Activity, Text, Outcome, Parent, Reason string }
	json.Unmarshal(e.Data, &d)
	q := r.quiet[e.Thread]
	switch e.Kind {
	case "turn_started":
		r.quiet[e.Thread] = &quiet{anchor: e.Pos, turn: e.Pos, since: e.Time}
	case "tool_started":
		if q != nil && !slices.ContainsFunc(q.tools, func(t tool) bool { return t.id == d.ID }) {
			q.steps++
			q.tools = append(q.tools, tool{id: d.ID, name: d.Tool, activity: d.Activity, parent: d.Parent, since: e.Time})
		}
		fallthrough
	case "tool_ended":
		if q == nil {
			break
		}
		parent := d.Parent
		for _, t := range q.tools {
			if t.id == d.ID {
				parent = t.parent
				break
			}
		}
		if d.Tool == "TodoWrite" && parent == "" {
			if plan, ok := todoPlan(d.Activity); ok {
				q.plan = plan
			}
		}
		if e.Kind == "tool_ended" {
			q.tools = slices.DeleteFunc(q.tools, func(t tool) bool { return t.id == d.ID })
		}
	case "plan_updated":
		if q != nil {
			q.plan = d.Text
		}
	case "turn_ended":
		if q == nil {
			break
		}
		delete(r.quiet, e.Thread)
		outcome := map[string]string{"completion": "done", "failure": "failed", "interrupted": "stopped", "blocked": "waiting for an answer"}[d.Outcome]
		if d.Outcome == "failure" && (d.Reason == "interrupted" || d.Reason == "stopped") {
			outcome = "stopped"
		}
		if outcome == "" {
			outcome = d.Outcome
		}
		if r.conv == nil {
			return nil
		}
		return []Row{{Event: e.Pos, From: q.turn, Part: linePart, Conv: r.conv(e.Thread), Decoration: true, Card: true, Op: Edit,
			Target: &RowKey{Event: q.anchor, Part: linePart}, Message: surface.Message{Text: fmt.Sprintf("%s · %d steps · %s", outcome, q.steps, duration(nonnegative(e.Time.Sub(q.since)))), Quiet: true}}}
	}
	return nil
}

func nonnegative(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d.Truncate(time.Second)
}

func todoPlan(text string) (string, bool) {
	text, ok := strings.CutPrefix(text, "arguments: ")
	if !ok {
		return "", false
	}
	var v struct {
		Todos *[]struct{ Content, Status string }
	}
	if json.NewDecoder(strings.NewReader(text)).Decode(&v) != nil || v.Todos == nil {
		return "", false
	}
	var b strings.Builder
	for _, t := range *v.Todos {
		mark := "[ ]"
		if t.Status == "completed" {
			mark = "[x]"
		} else if t.Status == "in_progress" {
			mark = "[~]"
		}
		fmt.Fprintf(&b, "- %s %s\n", mark, oneLine(t.Content))
	}
	return activity.Limit(strings.TrimSpace(b.String()), 1200), true
}
func oneLine(s string) string {
	return strings.Join(strings.Fields(activity.Limit(strings.Join(strings.Fields(activity.Text(s)), " "), 180)), " ")
}

func (f *FrontEnd) tick(ctx context.Context, r *reader, now time.Time) []Row {
	var rows []Row
	for id, q := range r.quiet {
		sv, err := f.svThread(ctx, r, id)
		if err != nil || sv.sv {
			continue
		}
		convs, err := f.convsOf(ctx, id)
		if err != nil {
			continue
		}
		// Each link has its own delivery state and clock; a slow link cannot
		// suppress another link's last update.
		for _, conv := range convs {
			copyReader := *r
			copyReader.conv = func(control.ThreadID) surface.Conversation { return conv }
			rows = append(rows, f.lineRows(ctx, &copyReader, now, id, q)...)
		}
	}
	return rows
}

func (f *FrontEnd) lineRows(ctx context.Context, r *reader, now time.Time, id control.ThreadID, q *quiet) []Row {
	conv := r.conv(id)
	m := f.cardMessage(ctx, id, q, now)
	var part int
	var data []byte
	var state string
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT part,message,state FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND event=? AND part>=? ORDER BY part DESC LIMIT 1`, f.Name, conv.Channel, conv.Thread, q.anchor, linePart).Scan(&part, &data, &state)
	row := Row{Event: q.anchor, From: q.turn, Part: linePart, Conv: conv, Decoration: true, Card: true, Message: m}
	if err == sql.ErrNoRows {
		return []Row{row}
	}
	if err != nil || state == "pending" && part == linePart {
		return nil
	}
	var postState string
	if err = f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT state FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND event=? AND part=?`, f.Name, conv.Channel, conv.Thread, q.anchor, linePart).Scan(&postState); err != nil || postState != "sent" {
		return nil
	}
	before, _, err := decode(data)
	if err != nil {
		return nil
	}
	if before.Text == m.Text && slices.Equal(before.Choices, m.Choices) {
		return nil
	}
	var last sql.NullInt64
	if err = f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT max(sent_at) FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND event=? AND part>? AND state='sent'`, f.Name, conv.Channel, conv.Thread, q.anchor, linePart).Scan(&last); err != nil {
		return nil
	}
	if state != "pending" && last.Valid && now.Sub(time.UnixMilli(last.Int64)) < f.editEvery() {
		return nil
	}
	row.Part = part + 1
	row.Op = Edit
	row.Target = &RowKey{Event: q.anchor, Part: linePart}
	return []Row{row}
}

func (f *FrontEnd) cardMessage(ctx context.Context, id control.ThreadID, q *quiet, now time.Time) surface.Message {
	var b strings.Builder
	if q.plan != "" {
		fmt.Fprintf(&b, "Plan:\n%s\n\n", q.plan)
	}
	step := "Thinking"
	if len(q.tools) > 0 {
		t := q.tools[len(q.tools)-1]
		step = f.stepText(ctx, id, t) + " · " + duration(nonnegative(now.Sub(t.since)))
	}
	stopped, err := f.stopped(ctx, id, q.turn)
	if err == nil && stopped {
		step = stoppingText
	}
	fmt.Fprintf(&b, "Now: %s\nSteps: %d · %s", step, q.steps, duration(nonnegative(now.Sub(q.since))))
	if f.DashboardURL != "" {
		fmt.Fprintf(&b, "\n[Live terminal](%s/?thread=%d)", strings.TrimRight(f.DashboardURL, "/"), id)
	}
	m := surface.Message{Text: activity.Limit(b.String(), 1900), Quiet: true}
	if !stopped && err == nil && q.turn != 0 {
		m.Choices = []surface.Choice{stopChoice(id, q.turn)}
	}
	return m
}

func (f *FrontEnd) stepText(ctx context.Context, id control.ThreadID, t tool) string {
	var args struct {
		Command, FilePath string `json:"-"`
	}
	// Only selected user-visible arguments are already present in Activity.
	// Never interpret results, environment, or transcript envelopes here.
	raw, ok := strings.CutPrefix(t.activity, "arguments: ")
	if !ok {
		return oneLine(t.name)
	}
	var fields map[string]json.RawMessage
	if json.NewDecoder(strings.NewReader(raw)).Decode(&fields) != nil {
		return oneLine(t.name)
	}
	json.Unmarshal(fields["command"], &args.Command)
	json.Unmarshal(fields["file_path"], &args.FilePath)
	switch t.name {
	case "Bash":
		words := strings.Fields(args.Command)
		if len(words) > 2 {
			words = words[:2]
		}
		if len(words) > 0 {
			return "Bash: " + oneLine(strings.Join(words, " "))
		}
	case "Read", "Edit", "Write", "MultiEdit":
		if args.FilePath == "" {
			break
		}
		path := args.FilePath
		if filepath.IsAbs(path) {
			if f.FileRoots == nil {
				break
			}
			var sessionID int64
			if f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT id FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, int64(id)).Scan(&sessionID) != nil {
				break
			}
			roots, err := f.FileRoots(ctx, id, sessionID)
			if err != nil || len(roots) == 0 {
				break
			}
			var errRel error
			path, errRel = filepath.Rel(roots[0], path)
			if errRel != nil || path == ".." || strings.HasPrefix(path, ".."+string(filepath.Separator)) {
				break
			}
		}
		path = filepath.Clean(path)
		if !filepath.IsLocal(path) {
			break
		}
		return oneLine(t.name) + ": " + oneLine(filepath.ToSlash(path))
	}
	return oneLine(t.name)
}
