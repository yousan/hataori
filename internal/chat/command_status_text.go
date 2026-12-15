package chat

import (
	"embed"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
)

//go:embed textcatalog/data/command.json
var statusTextFiles embed.FS

var loadStatusText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(statusTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// statusText composes the status command's lines in one language from the
// command catalog. Every value it inserts (machine, model, reason, title,
// last output, availability) is passed through as it is: the catalog
// inserts it once and never evaluates it.
type statusText struct {
	catalog  *textcatalog.Catalog
	language string
	b        strings.Builder
	err      error
}

func newStatusText(language string) (*statusText, error) {
	catalog, err := loadStatusText()
	if err != nil {
		return nil, err
	}
	return &statusText{catalog: catalog, language: language}, nil
}

// add appends the catalog line id rendered with params, given as name,
// value pairs. After the first error it does nothing.
func (s *statusText) add(id string, params ...string) {
	if s.err != nil {
		return
	}
	values := make(map[string]string, len(params)/2)
	for i := 0; i+1 < len(params); i += 2 {
		values[params[i]] = params[i+1]
	}
	line, err := s.catalog.Render(id, s.language, values)
	if err != nil {
		s.err = err
		return
	}
	s.b.WriteString(line)
}

// state is a thread state in the language: one of control's known states
// through its command.state entry, anything else as it is, never guessed
// to be a known state.
func (s *statusText) state(state control.State) string {
	if !knownState(state) || s.err != nil {
		return string(state)
	}
	text, err := s.catalog.Render("command.state."+string(state), s.language, map[string]string{})
	if err != nil {
		s.err = err
		return string(state)
	}
	return text
}

// knownState reports whether state is one of control's states, each of
// which has a command.state entry.
func knownState(state control.State) bool {
	switch state {
	case control.Creating, control.Idle, control.Running, control.Waiting,
		control.Asleep, control.Closed, control.Removed, control.Failed:
		return true
	}
	return false
}

func (s *statusText) result() (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.b.String(), nil
}

func statusTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func statusUnavailable(t control.ThreadInfo) bool {
	return t.Availability != nil && t.Availability.State != "ready"
}

// renderStatusLine is the status command's catalog line id, one without
// params, in language.
func renderStatusLine(language, id string) (string, error) {
	s, err := newStatusText(language)
	if err != nil {
		return "", err
	}
	s.add(id)
	return s.result()
}

// renderThreadStatus is threadStatus in language, en or ja: one thread's
// state, machine, model and last output. In en it is byte for byte
// threadStatus's text.
func renderThreadStatus(language string, t control.ThreadInfo) (string, error) {
	s, err := newStatusText(language)
	if err != nil {
		return "", err
	}
	id := strconv.FormatInt(int64(t.ID), 10)
	if a := t.Availability; statusUnavailable(t) {
		s.add("command.status.thread_unavailable", "thread", id, "availability", a.State,
			"since", statusTime(a.At), "state", s.state(t.State))
		if a.LastKnownAt != nil {
			s.add("command.status.last_known_at", "at", statusTime(*a.LastKnownAt))
		}
	} else {
		s.add("command.status.thread", "thread", id, "state", s.state(t.State))
	}
	if t.PlacementPending {
		s.add("command.status.placement", "reason", t.PlacementReason)
	} else if t.Machine != "" {
		s.add("command.status.machine", "machine", t.Machine)
	}
	if statusUnavailable(t) {
		s.add("command.status.unavailable", "reason", t.Availability.Reason)
	}
	if t.Model != "" {
		s.add("command.status.model", "model", t.Model)
		if t.Effort != "" {
			s.add("command.status.effort", "effort", t.Effort)
		}
	}
	if t.Last != "" {
		s.add("command.status.last", "last", t.Last)
	}
	return s.result()
}

// renderChannelStatus is channelStatus in language, en or ja: the open
// threads of a scope in the order given, at most statusMax of the newest
// (the tail), with how many older ones are not shown and how many are
// closed or removed. In en it is byte for byte channelStatus's text.
func renderChannelStatus(language string, ts []control.ThreadInfo) (string, error) {
	s, err := newStatusText(language)
	if err != nil {
		return "", err
	}
	var open []control.ThreadInfo
	closed := 0
	for _, t := range ts {
		if t.State == control.Closed || t.State == control.Removed {
			closed++
			continue
		}
		open = append(open, t)
	}
	if len(open) == 0 {
		s.add("command.status.no_open")
	} else {
		s.add("command.status.heading")
	}
	if len(open) > statusMax {
		s.add("command.status.older", "count", strconv.Itoa(len(open)-statusMax))
		open = open[len(open)-statusMax:]
	}
	for _, t := range open {
		id := strconv.FormatInt(int64(t.ID), 10)
		if a := t.Availability; statusUnavailable(t) {
			s.add("command.status.row_unavailable", "thread", id, "availability", a.State,
				"since", statusTime(a.At), "state", s.state(t.State))
		} else {
			s.add("command.status.row", "thread", id, "state", s.state(t.State))
		}
		if t.PlacementPending {
			s.add("command.status.row_placement")
		} else if t.Machine != "" {
			s.add("command.status.row_machine", "machine", t.Machine)
		}
		if statusUnavailable(t) {
			s.add("command.status.row_machine_unavailable")
		}
		if title, _, _ := strings.Cut(t.Title, "\n"); title != "" {
			s.add("command.status.row_title", "title", title)
		}
	}
	if closed > 0 {
		s.add("command.status.closed", "count", strconv.Itoa(closed))
	}
	return s.result()
}
