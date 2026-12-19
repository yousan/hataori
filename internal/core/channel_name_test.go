package core

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

func TestChannelNameOwnerScopeVersionAndReadBack(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	f.core.ObserveChannelNames(ctx)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s", "off"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}
	a := f.core.As(caller).(control.ChannelNameSettings)
	before := f.core.Scopes["s"]
	initial, err := a.ChannelName(ctx, "s")
	if err != nil || initial.Name != "" || initial.Version == "" {
		t.Fatalf("initial: %+v %v", initial, err)
	}
	for _, name := range []string{" x", "x\ny", strings.Repeat("x", MaxName+1), string([]byte{255})} {
		if _, err := a.SetChannelName(ctx, "s", initial.Version, name); !errors.Is(err, control.ErrSettingInvalid) {
			t.Fatalf("accepted %q: %v", name, err)
		}
	}
	for _, version := range []string{"", "stale"} {
		if _, err := a.SetChannelName(ctx, "s", version, "Project garden"); !errors.Is(err, control.ErrSettingConflict) {
			t.Fatalf("accepted stale: %v", err)
		}
	}
	saved, err := a.SetChannelName(ctx, "s", initial.Version, "架空の作業室")
	if err != nil || saved.Name != "架空の作業室" || saved.Version == initial.Version {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if _, err := a.SetChannelName(ctx, "s", initial.Version, "lost update"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("stale writer replaced name", err)
	}
	read, err := a.ChannelName(ctx, "s")
	if err != nil || read != saved {
		t.Fatalf("read-back: %+v %v", read, err)
	}
	// New API handles read durable state, not a saved browser/cache value.
	read, err = f.core.As(caller).(control.ChannelNameSettings).ChannelName(ctx, "s")
	if err != nil || read != saved {
		t.Fatal("new handle lost saved name", err)
	}
	list, err := f.owner.Scopes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sc := range list {
		if sc.Key == "s" {
			found = sc.Name != saved.Name
		}
	}
	if !found {
		t.Fatal("public Scopes semantics changed")
	}
	if !reflect.DeepEqual(before, f.core.Scopes["s"]) || len(f.runner.calls) != 0 {
		t.Fatal("display edit changed policy or started worker")
	}
	for _, mutate := range []func(*control.Caller){
		func(c *control.Caller) { c.Principal = "other" },
		func(c *control.Caller) { c.Principal = "" },
		func(c *control.Caller) { c.Scopes = []string{"off"} },
		func(c *control.Caller) { c.May = 0 },
		func(c *control.Caller) { c.From = "chat:agent" },
		func(c *control.Caller) { c.Via = "plugin" },
		func(c *control.Caller) { c.NoText = true },
		func(c *control.Caller) { c.Propose = true },
		func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Scopes"}} },
	} {
		c := caller
		mutate(&c)
		denied := f.core.As(c).(control.ChannelNameSettings)
		if _, err := denied.ChannelName(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("read accepted %+v: %v", c, err)
		}
		if _, err := denied.SetChannelName(ctx, "s", saved.Version, "denied"); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("write accepted %+v: %v", c, err)
		}
	}
	readOnly := caller
	readOnly.May = control.OpRead
	if _, err := f.core.As(readOnly).(control.ChannelNameSettings).SetChannelName(ctx, "s", saved.Version, "no permission"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("read permission allowed write", err)
	}
	same, err := a.SetChannelName(ctx, "s", saved.Version, saved.Name)
	if err != nil || same.Name != saved.Name || same.Version == saved.Version {
		t.Fatal("same-value save reused version", err)
	}
	saved = same
	cleared, err := a.SetChannelName(ctx, "s", saved.Version, "")
	if err != nil || cleared.Name != "" || cleared.Version == initial.Version {
		t.Fatal("clear lost monotonic revision", err)
	}
	if _, err := a.SetChannelName(ctx, "s", initial.Version, "ABA"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("ABA accepted", err)
	}
	retained, err := a.SetChannelName(ctx, "s", cleared.Version, "retained")
	if err != nil {
		t.Fatal(err)
	}
	sc := f.core.Scopes["s"]
	sc.Owner = "replacement"
	f.core.Scopes["s"] = sc
	changed, err := a.ChannelName(ctx, "s")
	if err != nil || changed.Name != "" || changed.Version == retained.Version {
		t.Fatal("override transferred to another client", err)
	}
	if _, err := a.SetChannelName(ctx, "s", retained.Version, "old binding"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("old binding accepted", err)
	}
	configured, err := a.SetChannelName(ctx, "s", changed.Version, "label")
	if err != nil {
		t.Fatal(err)
	}
	sc.Name = "New configured fallback"
	f.core.Scopes["s"] = sc
	changed, err = a.ChannelName(ctx, "s")
	if err != nil || changed.Name != "" || changed.Configured != sc.Name || changed.Version == configured.Version {
		t.Fatal("configured-name change retained override", err)
	}
	if _, err := a.SetChannelName(ctx, "s", changed.Version, "old owner label"); err != nil {
		t.Fatal(err)
	}
	f.core.People = people.New(nil, "replacement-owner", nil)
	if _, err := a.ChannelName(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("old owner retained read", err)
	}
	if _, err := a.SetChannelName(ctx, "s", changed.Version, "old owner"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("old owner retained write", err)
	}
	caller.Principal = "replacement-owner"
	changed, err = f.core.As(caller).(control.ChannelNameSettings).ChannelName(ctx, "s")
	if err != nil || changed.Name != "" {
		t.Fatal("label transferred to replacement owner", err)
	}
}
