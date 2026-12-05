package core

import (
	"context"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestFreshWakeLeavesPersistentTurnContextUntouched(t *testing.T) {
	k := newTalks(t, 1)
	id := k.idles(t, "conversation")
	k.sleeps(t, id)
	calls := 0
	k.core.TurnContext = func(context.Context, *store.Tx, int64) (string, error) {
		calls++
		return "persistent file changes\n", nil
	}
	api := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
	if err := api.Send(context.Background(), id, "fresh", control.Input{Text: "fresh input"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("fresh wake advanced the persistent context %d times", calls)
	}
}
