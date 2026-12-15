package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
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
	scope        string
	since        time.Time
	tools        []tool
	steps        int
	plan         string
}
type tool struct {
	id, name, summary string
	since             time.Time
}

func (f *FrontEnd) editEvery() time.Duration { return 5 * time.Second }
func (f *FrontEnd) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (r *reader) track(e control.Event) []Row {
	var d struct{ ID, Tool, Summary, Text, Outcome, Reason string }
	json.Unmarshal(e.Data, &d)
	q := r.quiet[e.Thread]
	switch e.Kind {
	case "request", "answer", "request_withdrawn", "state":
		if r.asks == nil {
			r.asks = map[control.ThreadID]*lampState{}
		}
		if r.asks[e.Thread] == nil {
			r.asks[e.Thread] = &lampState{}
		}
		r.asks[e.Thread].questions(e)
	case "turn_started":
		r.quiet[e.Thread] = &quiet{anchor: e.Pos, turn: e.Pos, scope: e.Scope, since: e.Time}
	case "tool_started":
		if q != nil && !slices.ContainsFunc(q.tools, func(t tool) bool { return t.id == d.ID }) {
			q.steps++
			q.tools = append(q.tools, tool{id: d.ID, name: d.Tool, summary: d.Summary, since: e.Time})
		}
		fallthrough
	case "tool_ended":
		if q == nil {
			break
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
		// A question still open when the turn completes waits for its
		// answer, as the lamp and the ping say (lamps).
		if d.Outcome == "completion" && r.asks[e.Thread] != nil && len(r.asks[e.Thread].open) > 0 {
			d.Outcome = "blocked"
		}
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
	if before.Text == m.Text && slices.Equal(before.Choices, m.Choices) && slices.Equal(before.Links, m.Links) {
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
	// Stored events carry the thread's source scope. Its activity policy
	// applies to every authorized link, including after reader recovery.
	details := f.progressMode(q.scope) != activity.Off
	var b strings.Builder
	if details && q.plan != "" {
		fmt.Fprintf(&b, "Plan:\n%s\n\n", q.plan)
	}
	step := "Thinking"
	if len(q.tools) > 0 {
		t := q.tools[len(q.tools)-1]
		step = oneLine(t.name)
		if details && t.summary != "" {
			if summary := oneLine(t.summary); summary != "" {
				step = summary
			}
		}
		step += " · " + duration(nonnegative(now.Sub(t.since)))
	}
	stopped, err := f.stopped(ctx, id, q.turn)
	if err == nil && stopped {
		step = stoppingText
	}
	fmt.Fprintf(&b, "Now: %s\nSteps: %d · %s", step, q.steps, duration(nonnegative(now.Sub(q.since))))
	m := surface.Message{Text: activity.Limit(b.String(), 1900), Quiet: true}
	if link := terminalURL(f.DashboardURL, id); link != "" {
		m.Links = []surface.Link{{Label: "Live terminal", URL: link}}
	}
	if !stopped && err == nil && q.turn != 0 {
		m.Choices = []surface.Choice{stopChoice(id, q.turn)}
	}
	return m
}

// Accept only a dashboard base, never a sign-in URL or credential-bearing URL.
func terminalURL(base string, id control.ThreadID) string {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	u.Path = "/"
	q := u.Query()
	q.Set("thread", fmt.Sprint(id))
	u.RawQuery = q.Encode()
	return u.String()
}

// progressText is the English text of the quiet-gap progress line. Status
// cards replaced the line, so no front end posts it any more; it stays as the
// source of the English text that internal/chat/textcatalog and
// progressLineText check against.
func progressText(el time.Duration, tools []tool) string {
	el = el.Truncate(time.Second)
	s := "Still working: " + duration(el) + " without output."
	if len(tools) > 0 {
		s += " Running " + tools[len(tools)-1].name + "."
	}
	return s
}
