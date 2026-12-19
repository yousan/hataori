package supervisor

import (
	"context"
	"slices"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// CapacityObservation contains already-authorized facts, not permission to read
// a thread. CurrentSession identifies the thread's current session; Session
// identifies the session whose Snapshot was observed. A nil Snapshot means its
// current state/turn could not be observed, even if Thread retains an old state.
// LastEnded is the last known turn end of the thread; zero means unknown.
type CapacityObservation struct {
	Thread         control.ThreadInfo
	CurrentSession int64
	Session        int64
	Snapshot       *session.Snapshot
	LastEnded      time.Time
}

// IdleWorker describes an observed idle or asleep ordinary thread. Title is
// given only when list_threads would show the thread in full; otherwise it is
// empty and Withheld is set (design, section 7.1, "Text by others", rule 4).
type IdleWorker struct {
	Thread    control.ThreadID
	Title     string
	LastEnded time.Time // zero means unknown, not the thread's update time
	Withheld  bool      // the title is withheld: text from outside marks the thread, or its provenance is unknown
}

// CapacitySnapshot counts only known current activity. Unavailable or
// inconsistent observations contribute to neither count.
type CapacitySnapshot struct {
	Running int
	Idle    int
	Workers []IdleWorker // idle/asleep workers, ordered by thread ID
}

// SnapshotCapacity summarizes observations in scope without I/O or dispatch.
// The caller supplies observations oldest first: a later observation of the
// same thread replaces the entire earlier one, including unavailable facts.
// Observations must bind current-session identity and state/turn consistently;
// retained thread state alone is not evidence of present activity. This helper
// neither authorizes observation nor extends the caller's visibility. A non-ready
// machine availability or paused I/O means the retained state is not current.
func SnapshotCapacity(scope string, observations []CapacityObservation) CapacitySnapshot {
	var out CapacitySnapshot
	if scope == "" {
		return out
	}
	latest := make(map[control.ThreadID]CapacityObservation, len(observations))
	for _, o := range observations {
		latest[o.Thread.ID] = o
	}
	for _, o := range latest {
		t := o.Thread
		if t.ID <= 0 || t.Scope != scope || t.Kind != control.KindOrdinary || t.Confined || t.PlacementPending {
			continue
		}
		if t.Availability != nil && t.Availability.State != "ready" || t.IOPaused != "" {
			continue
		}
		if o.CurrentSession <= 0 || o.Session != o.CurrentSession || o.Snapshot == nil {
			continue
		}
		s := o.Snapshot
		if s.State != t.State {
			continue
		}
		switch s.State {
		case control.Running:
			if s.Turn != nil {
				out.Running++
			}
		case control.Idle, control.Asleep:
			if s.Turn == nil {
				out.Workers = append(out.Workers, idleWorker(scope, t, o.LastEnded))
				out.Idle++
			}
		}
	}
	slices.SortFunc(out.Workers, func(a, b IdleWorker) int {
		if a.Thread < b.Thread {
			return -1
		}
		if a.Thread > b.Thread {
			return 1
		}
		return 0
	})
	return out
}

// idleWorker gives t's title exactly when listedEntry would list t in full.
// The marks are read from t itself, so the listing revision is a constant.
func idleWorker(scope string, t control.ThreadInfo, ended time.Time) IdleWorker {
	w := IdleWorker{Thread: t.ID, LastEnded: ended}
	if e := listedEntry(context.Background(), scope, 1, t); e.Metadata != nil {
		w.Title = e.Metadata.Title
	} else {
		w.Withheld = true
	}
	return w
}
