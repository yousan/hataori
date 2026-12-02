package core

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

func TestConversationLimitAuthorityVersionAndScheduling(t *testing.T) {
	ctx := context.Background()
	k := newTalks(t, 1)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}
	a := k.core.As(caller).(control.ConversationLimits)
	running := k.runs(t, "running")
	waiting := k.call(t, "waiting")
	current, err := a.ConversationLimit(ctx, "s")
	if err != nil || current.Limit != 1 || current.Configured != 1 || current.Version == "" {
		t.Fatal(current, err)
	}
	before := k.core.Scopes["s"]
	want(t, "read did not free a place", k.pass(t), "")
	for _, cap := range []int{-1, 0, 65} {
		if _, err := a.SetConversationLimit(ctx, "s", current.Version, cap, cap); !errors.Is(err, control.ErrLimitInvalid) {
			t.Fatal("invalid accepted", cap, err)
		}
	}
	if _, err := a.SetConversationLimit(ctx, "s", current.Version, 2, 1); !errors.Is(err, control.ErrLimitInvalid) {
		t.Fatal("unconfirmed change", err)
	}
	for _, version := range []string{"", "stale"} {
		if _, err := a.SetConversationLimit(ctx, "s", version, 2, 2); !errors.Is(err, control.ErrLimitConflict) {
			t.Fatal("stale accepted", err)
		}
	}
	for _, mutate := range []func(*control.Caller){
		func(c *control.Caller) { c.Principal = "other" }, func(c *control.Caller) { c.Principal = "" }, func(c *control.Caller) { c.Scopes = []string{"off"} },
		func(c *control.Caller) { c.May = 0 }, func(c *control.Caller) { c.From = "chat:agent" }, func(c *control.Caller) { c.Via = "plugin" },
		func(c *control.Caller) { c.Propose = true }, func(c *control.Caller) { c.NoText = true }, func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Scopes"}} },
	} {
		denied := caller
		mutate(&denied)
		api := k.core.As(denied).(control.ConversationLimits)
		if _, err := api.ConversationLimit(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("read accepted", denied, err)
		}
		if _, err := api.SetConversationLimit(ctx, "s", current.Version, 2, 2); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("write accepted", denied, err)
		}
	}
	ro := caller
	ro.May = control.OpRead
	if _, err := k.core.As(ro).(control.ConversationLimits).SetConversationLimit(ctx, "s", current.Version, 2, 2); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("read-only wrote", err)
	}
	saved, err := a.SetConversationLimit(ctx, "s", current.Version, 2, 2)
	if err != nil || saved.Limit != 2 || saved.Configured != 1 || saved.Version == current.Version {
		t.Fatal(saved, err)
	}
	actual, err := a.ConversationLimit(ctx, "s")
	if err != nil || actual != saved {
		t.Fatal("read-back", actual, err)
	}
	if !reflect.DeepEqual(before, k.core.Scopes["s"]) || k.threadState(t, running) != control.Running || k.threadState(t, waiting) != control.Asleep {
		t.Fatal("save changed configured policy or running workers")
	}
	want(t, "saved cap frees queued place", k.pass(t), "start waiting")
	k.ready(t, waiting)
	lower, err := a.SetConversationLimit(ctx, "s", saved.Version, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if k.threadState(t, running) != control.Running || k.threadState(t, waiting) != control.Running {
		t.Fatal("lower cap stopped running turn")
	}
	next := k.call(t, "next")
	want(t, "lower cap retains queue", k.pass(t), "")
	if k.threadState(t, next) != control.Asleep {
		t.Fatal("lower cap ignored on new input")
	}
	same, err := a.SetConversationLimit(ctx, "s", lower.Version, 1, 1)
	if err != nil || same.Version == lower.Version {
		t.Fatal("revision reused", err)
	}
	if _, err := a.SetConversationLimit(ctx, "s", lower.Version, 2, 2); !errors.Is(err, control.ErrLimitConflict) {
		t.Fatal("old revision accepted", err)
	}
	sc := before
	sc.ConversationsAtOnce = 3
	k.core.Scopes["s"] = sc
	changed, err := a.ConversationLimit(ctx, "s")
	if err != nil || changed.Limit != 3 || changed.Version == same.Version {
		t.Fatal("source binding", changed, err)
	}
	if _, err := a.SetConversationLimit(ctx, "s", same.Version, 2, 2); !errors.Is(err, control.ErrLimitConflict) {
		t.Fatal("old binding accepted", err)
	}
	sc.ConversationsAtOnce = 0
	k.core.Scopes["s"] = sc
	if _, err := a.ConversationLimit(ctx, "s"); !errors.Is(err, control.ErrLimitInvalid) {
		t.Fatal("enabled new supervisor scheduler", err)
	}
	k.core.People = people.New(nil, "new-owner", nil)
	if _, err := a.ConversationLimit(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("old owner read", err)
	}
}
