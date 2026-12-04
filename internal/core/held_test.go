package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// A person's message refused because a wake's conversation of its thread
// runs is held until it is taken, or until HeldFor has passed since it was
// last refused (#1411).
func TestAnInputRefusedByAWakesConversationIsHeld(t *testing.T) {
	k := newTalks(t, 2)
	a := k.idles(t, "a")
	k.sleeps(t, a)
	now := time.Now()
	k.core.held.now = func() time.Time { return now }
	fresh := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
	if err := fresh.Send(context.Background(), a, "w", control.Input{Text: "w"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if k.core.InputHeld(a) {
		t.Fatal("held before any input was refused")
	}
	k.ready(t, a)
	if err := k.sayAs(control.Caller{}, a, "m", control.Deliver); !errors.Is(err, ErrBusy) {
		t.Fatalf("a message to a wake's conversation: %v, want ErrBusy", err)
	}
	if !k.core.InputHeld(a) {
		t.Fatal("a refused message is not held")
	}
	now = now.Add(HeldFor - time.Second)
	if !k.core.InputHeld(a) {
		t.Fatal("not held within HeldFor")
	}
	now = now.Add(time.Second)
	if k.core.InputHeld(a) {
		t.Fatal("still held HeldFor after its last refusal")
	}
	if err := k.sayAs(control.Caller{}, a, "m", control.Deliver); !errors.Is(err, ErrBusy) {
		t.Fatalf("tried again: %v, want ErrBusy", err)
	}
	if !k.core.InputHeld(a) {
		t.Fatal("refused again, not held")
	}
	k.ends(t, a)
	k.sleeps(t, a)
	k.say(t, a, "m")
	if k.core.InputHeld(a) {
		t.Fatal("held after it was taken")
	}
}
