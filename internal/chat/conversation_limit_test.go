package chat

import (
	"context"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestLimitSuppressionMatchesScopeStopKinds(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation, control.KindLookup, control.KindOrdinary} {
		t.Run(string(kind), func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, _ := f.started(t)
			f.setKind(t, id, kind)
			_, handled, err := f.fe.supervisorAvailability(context.Background(), &reader{}, control.Event{Thread: id}, eventData{Outcome: "failure", Reason: "limit"})
			want := kind == control.KindSupervisor || kind == control.KindConversation
			if err != nil || handled != want {
				t.Fatalf("handled=%v err=%v, want %v", handled, err, want)
			}
		})
	}
}
