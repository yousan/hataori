package chat

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
)

//go:embed textcatalog/data/supervision.json
var supervisionTextFiles embed.FS

var loadSupervisionText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(supervisionTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// supervisorAvailability reports provider outages of the supervisor's own
// thread. The event log is the source of truth so restarts retain both
// deduplication and recovery. Nothing here interprets a provider's message.
// The lines are in the language of the event's scope.
func (f *FrontEnd) supervisorAvailability(ctx context.Context, r *reader, e control.Event, d eventData) (line string, handled bool, err error) {
	if d.Outcome == "failure" && d.Reason == "limit" {
		// The supervisor's waker posts the one notice of the stop this
		// makes, which says until when (supervisor.LimitStopped, or
		// supervisor.LimitPassed when that has passed), or, when the
		// fallback holds the stop, what it waits for (supervisor.LimitHeld).
		t, err := f.svThread(ctx, r, e.Thread)
		if err != nil || !(t.own || t.talk) {
			return "", false, err
		}
		return "", true, nil
	}
	unavailable := d.Outcome == "failure" && d.Reason == "unavailable"
	if !unavailable && d.Outcome != "completion" {
		return "", false, nil
	}
	t, err := f.svThread(ctx, r, e.Thread)
	if err != nil || !t.own {
		return "", false, err
	}
	rows, err := f.Outbox.Store.DB.QueryContext(ctx, `SELECT data FROM events
  WHERE thread_id = ? AND kind = 'turn_ended' AND pos < ? ORDER BY pos DESC`, int64(e.Thread), e.Pos)
	if err != nil {
		return "", false, fmt.Errorf("chat: reading supervisor availability: %w", err)
	}
	defer rows.Close()
	var previous *eventData
	lost := false
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return "", false, err
		}
		var before eventData
		if err := json.Unmarshal(raw, &before); err != nil {
			return "", false, fmt.Errorf("chat: reading supervisor turn end: %w", err)
		}
		if before.Outcome == "completion" {
			break
		}
		if before.Outcome == "failure" {
			if previous == nil {
				previous = &before
			}
			lost = lost || before.Reason == "unavailable"
			if unavailable {
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return "", false, err
	}
	if unavailable {
		if previous != nil && previous.Reason == d.Reason && previous.Detail == d.Detail {
			return "", true, nil
		}
		if d.Detail == "" {
			line, err := f.supervisionText(e.Scope, "supervision.unavailable", nil)
			return line, err == nil, err
		}
		line, err := f.supervisionText(e.Scope, "supervision.unavailable_detail", map[string]string{"detail": d.Detail})
		return line, err == nil, err
	}
	if lost {
		line, err := f.supervisionText(e.Scope, "supervision.available_again", nil)
		return line, err == nil, err
	}
	return "", false, nil
}

// supervisionText renders the supervision catalog entry id in scope's
// language. Values are inserted once, as they are: a provider's detail is
// neither cut nor interpreted here.
func (f *FrontEnd) supervisionText(scope, id string, values map[string]string) (string, error) {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return "", err
	}
	c, err := loadSupervisionText()
	if err != nil {
		return "", err
	}
	return c.Render(id, language, values)
}

func failureDetail(line, detail string) string {
	if detail != "" {
		return line + "\n" + detail
	}
	return line
}
