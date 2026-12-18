package supervisor

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// These fixtures are typed daemon facts, not invented agent/service payloads.
func capacityWorker(id control.ThreadID, state control.State) CapacityObservation {
	s := &session.Snapshot{State: state}
	if state == control.Running {
		s.Turn = &session.OpenTurn{By: session.ByCaller}
	}
	return CapacityObservation{
		Thread:         control.ThreadInfo{ID: id, Scope: "work", Kind: control.KindOrdinary, State: state, Title: "worker"},
		CurrentSession: 10, Session: 10, Snapshot: s,
	}
}

func TestCapacitySnapshotFilters(t *testing.T) {
	tests := []struct {
		name   string
		change func(*CapacityObservation)
	}{
		{"other scope", func(o *CapacityObservation) { o.Thread.Scope = "private" }},
		{"missing scope", func(o *CapacityObservation) { o.Thread.Scope = "" }},
		{"supervisor", func(o *CapacityObservation) { o.Thread.Kind = control.KindSupervisor }},
		{"conversation", func(o *CapacityObservation) { o.Thread.Kind = control.KindConversation }},
		{"lookup", func(o *CapacityObservation) { o.Thread.Kind = control.KindLookup }},
		{"unknown kind", func(o *CapacityObservation) { o.Thread.Kind = "" }},
		{"future kind", func(o *CapacityObservation) { o.Thread.Kind = "future" }},
		{"confined", func(o *CapacityObservation) { o.Thread.Confined = true }},
		{"no thread", func(o *CapacityObservation) { o.Thread.ID = 0 }},
		{"pending placement", func(o *CapacityObservation) { o.Thread.PlacementPending = true }},
		{"paused I/O", func(o *CapacityObservation) { o.Thread.IOPaused = "unavailable" }},
		{"no observation", func(o *CapacityObservation) { o.Snapshot = nil }},
		{"no current session", func(o *CapacityObservation) { o.CurrentSession = 0 }},
		{"old session", func(o *CapacityObservation) { o.CurrentSession++ }},
		{"unidentified session", func(o *CapacityObservation) { o.Session = 0 }},
		{"state disagreement", func(o *CapacityObservation) { o.Thread.State = control.Creating }},
	}
	for _, availability := range []string{"away", "checking", "catching_up", "unavailable", "future", ""} {
		tests = append(tests, struct {
			name   string
			change func(*CapacityObservation)
		}{
			"availability/" + availability, func(o *CapacityObservation) {
				o.Thread.Availability = &control.MachineAvailability{State: availability}
				o.Thread.Availability.LastKnownState = o.Thread.State
			},
		})
	}
	for _, tt := range tests {
		for _, state := range []control.State{control.Running, control.Idle, control.Asleep} {
			t.Run(tt.name+"/"+string(state), func(t *testing.T) {
				o := capacityWorker(1, state)
				tt.change(&o)
				if got := SnapshotCapacity("work", []CapacityObservation{o}); !reflect.DeepEqual(got, CapacitySnapshot{}) {
					t.Fatalf("excluded observation contributed: %+v", got)
				}
			})
		}
	}
}

func TestCapacitySnapshotCurrentTurn(t *testing.T) {
	for _, state := range []control.State{control.Creating, control.Running, control.Waiting, control.Idle, control.Asleep, control.Closed, control.Removed, control.Failed, "", "future"} {
		for _, open := range []bool{false, true} {
			name := string(state) + "/ended"
			if open {
				name = string(state) + "/open"
			}
			t.Run(name, func(t *testing.T) {
				o := capacityWorker(1, state)
				o.Thread.Terminal = "observed-terminal"
				o.Thread.Turns = 5
				o.LastEnded = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
				o.Snapshot.Turn = nil
				if open {
					o.Snapshot.Turn = &session.OpenTurn{By: session.ByTerminal}
				}
				want := CapacitySnapshot{}
				if state == control.Running && open {
					want.Running = 1
				}
				if (state == control.Idle || state == control.Asleep) && !open {
					want.Idle = 1
					want.Workers = []IdleWorker{{Thread: 1, Title: "worker", LastEnded: o.LastEnded}}
				}
				if got := SnapshotCapacity("work", []CapacityObservation{o}); !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			})
		}
	}
}

func TestCapacitySnapshotMixedAndDuplicates(t *testing.T) {
	ended := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	idle := capacityWorker(3, control.Idle)
	idle.LastEnded = ended
	asleep := capacityWorker(2, control.Asleep)
	asleep.Thread.Updated = ended.Add(time.Hour) // never a substitute for a turn end
	other := capacityWorker(4, control.Running)
	other.Thread.Scope = "other"
	conversation := capacityWorker(5, control.Idle)
	conversation.Thread.Kind = control.KindConversation
	observations := []CapacityObservation{idle, capacityWorker(1, control.Running), asleep, other, conversation, capacityWorker(6, control.Closed), idle, asleep}
	want := CapacitySnapshot{Running: 1, Idle: 2, Workers: []IdleWorker{{Thread: 2, Title: "worker"}, {Thread: 3, Title: "worker", LastEnded: ended}}}
	for i := 0; i < 3; i++ {
		got := SnapshotCapacity("work", observations)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		got.Workers[0].Title = "caller changed result"
	}
	if got := SnapshotCapacity("", observations); !reflect.DeepEqual(got, CapacitySnapshot{}) {
		t.Fatalf("empty scope included threads: %+v", got)
	}
}

func TestCapacitySnapshotReplacement(t *testing.T) {
	old := capacityWorker(1, control.Idle)
	old.LastEnded = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name   string
		change func(*CapacityObservation)
		want   CapacitySnapshot
	}{
		{"new running session", func(o *CapacityObservation) {}, CapacitySnapshot{Running: 1}},
		{"new idle session has unknown end", func(o *CapacityObservation) {
			o.Thread.State, o.Snapshot.State, o.Snapshot.Turn = control.Idle, control.Idle, nil
		}, CapacitySnapshot{Idle: 1, Workers: []IdleWorker{{Thread: 1, Title: "worker"}}}},
		{"away replacement", func(o *CapacityObservation) {
			o.Thread.Availability = &control.MachineAvailability{State: "away"}
			o.Thread.Availability.LastKnownState = o.Thread.State
		}, CapacitySnapshot{}},
		{"new unavailable session", func(o *CapacityObservation) { o.Snapshot = nil }, CapacitySnapshot{}},
		{"old session observation", func(o *CapacityObservation) { o.Session = old.Session }, CapacitySnapshot{}},
		{"closed replacement", func(o *CapacityObservation) { o.Thread.State, o.Snapshot.State = control.Closed, control.Closed }, CapacitySnapshot{}},
		{"other scope replaces eligible entry", func(o *CapacityObservation) { o.Thread.Scope = "other" }, CapacitySnapshot{}},
		{"unknown kind replaces eligible entry", func(o *CapacityObservation) { o.Thread.Kind = "" }, CapacitySnapshot{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			later := capacityWorker(1, control.Running)
			later.CurrentSession, later.Session = 11, 11
			tt.change(&later)
			got := SnapshotCapacity("work", []CapacityObservation{old, old, later, later})
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCapacitySnapshotReadyAvailability(t *testing.T) {
	for _, state := range []control.State{control.Running, control.Idle, control.Asleep} {
		t.Run(string(state), func(t *testing.T) {
			o := capacityWorker(1, state)
			want := SnapshotCapacity("work", []CapacityObservation{o})
			o.Thread.Availability = &control.MachineAvailability{State: "ready"}
			if got := SnapshotCapacity("work", []CapacityObservation{o}); !reflect.DeepEqual(got, want) {
				t.Fatalf("ready machine: got %+v, want %+v", got, want)
			}
		})
	}
}

// A marked or unknown-provenance idle worker keeps its number and turn end but
// not its title, and its title is kept exactly when list_threads would show
// the thread in full (design, section 7.1, "Text by others", rule 4).
func TestCapacitySnapshotWithholdsMarkedTitles(t *testing.T) {
	marked := listedSource
	ended := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		change   func(*control.ThreadInfo)
		withheld bool
	}{
		{"unmarked", func(*control.ThreadInfo) {}, false},
		{"unmarked with turns", func(t *control.ThreadInfo) { t.Turns = 3 }, false},
		{"current conversation", func(t *control.ThreadInfo) { t.Outside = marked }, true},
		{"last turn", func(t *control.ThreadInfo) { t.LastOutside = marked }, true},
		{"last text", func(t *control.ThreadInfo) { t.LastTextOutside = marked }, true},
		{"title conversation", func(t *control.ThreadInfo) { t.TitleOutside = marked }, true},
		{"all", func(t *control.ThreadInfo) {
			t.Outside, t.LastOutside, t.LastTextOutside, t.TitleOutside = marked, marked, marked, marked
		}, true},
		{"empty marks", func(t *control.ThreadInfo) {
			t.Outside, t.TitleOutside = []control.OutsideText{}, []control.OutsideText{}
		}, false},
	}
	for _, tt := range tests {
		for _, state := range []control.State{control.Idle, control.Asleep} {
			t.Run(tt.name+"/"+string(state), func(t *testing.T) {
				o := capacityWorker(4, state)
				o.LastEnded = ended
				tt.change(&o.Thread)
				running := capacityWorker(9, control.Running)
				running.Thread.Outside = marked
				got := SnapshotCapacity("work", []CapacityObservation{o, running})
				want := IdleWorker{Thread: 4, Title: "worker", LastEnded: ended}
				if tt.withheld {
					want.Title, want.Withheld = "", true
				}
				if got.Running != 1 || got.Idle != 1 || !reflect.DeepEqual(got.Workers, []IdleWorker{want}) {
					t.Fatalf("got %+v, want running 1, idle 1, workers [%+v]", got, want)
				}
				listed := listedEntry(context.Background(), "work", 1, o.Thread).Metadata != nil
				if listed == got.Workers[0].Withheld || listed != (got.Workers[0].Title != "") {
					t.Fatalf("list_threads in full %v, capacity gave %+v", listed, got.Workers[0])
				}
			})
		}
	}
}
