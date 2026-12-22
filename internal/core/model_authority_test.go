package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

func modelAuthorityFixture() (*Core, control.Caller, control.ModelTarget) {
	d := people.New([]people.Person{
		{Name: "owner", IDs: []string{"chat:owner"}},
		{Name: "member", IDs: []string{"chat:member"}},
	}, "owner", map[string][]string{"scope": {"member"}})
	c := &Core{People: d, Agent: "fixture", Agents: map[string]AgentDefaults{"fixture": {}},
		Scopes: map[string]Scope{"scope": {Enabled: true, Owner: "chat"}},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil))}
	return c, control.Caller{Principal: "owner", Scopes: []string{"scope"}, May: control.OpRead | control.OpModelControl},
		control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: "scope"}
}

func TestModelAuthorityPermissionMatrix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*control.Caller)
		read  bool
		write bool
	}{
		{"owner", func(*control.Caller) {}, true, true},
		{"owner chat", func(c *control.Caller) { c.From = "chat:owner" }, true, true},
		{"member", func(c *control.Caller) { c.Principal = "member" }, true, false},
		{"spoofed owner", func(c *control.Caller) { c.From = "chat:member" }, true, false},
		{"guest identity", func(c *control.Caller) { c.From = "chat:guest" }, false, false},
		{"empty principal", func(c *control.Caller) { c.Principal = "" }, false, false},
		{"wrong scope", func(c *control.Caller) { c.Scopes = []string{"other"} }, false, false},
		{"read grant only", func(c *control.Caller) { c.May = control.OpRead }, true, false},
		{"input is not a model grant", func(c *control.Caller) { c.May = control.OpRead | control.OpStart | control.OpSend }, true, false},
		{"supervisor", func(c *control.Caller) { c.OrdinaryOnly = true }, true, false},
		{"proposal", func(c *control.Caller) { c.Propose = true }, true, false},
		{"session token", func(c *control.Caller) { c.AsksIn = 1 }, true, false},
		{"plugin", func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"ModelPreferences"}} }, true, false},
		{"restricted operation", func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Threads"}} }, false, false},
		{"approved proposal is not a human route", func(c *control.Caller) { c.Via = control.ViaProposal }, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, caller, target := modelAuthorityFixture()
			tc.edit(&caller)
			a := c.As(caller).(*api)
			for _, action := range []control.ModelAction{control.ModelRead, control.ModelSet, control.ModelClear} {
				got, err := a.authorizeModelControl(context.Background(), target, action)
				want := tc.write
				if action == control.ModelRead {
					want = tc.read
				}
				if (err == nil) != want {
					t.Fatalf("%s: authority = %+v, error = %v, allowed = %v", action, got, err, want)
				}
				if err != nil && (!errors.Is(err, ErrForbidden) || got != (modelAuthority{})) {
					t.Fatalf("refusal leaked target data or changed error: %+v, %v", got, err)
				}
				if err == nil && got != (modelAuthority{Scope: "scope", Client: "chat", Owner: "owner", Agent: "fixture"}) {
					t.Fatalf("wrong server-resolved authority: %+v", got)
				}
			}
		})
	}
}

func TestModelAuthorityRechecksCurrentIdentityAndTarget(t *testing.T) {
	c, caller, target := modelAuthorityFixture()
	caller.From = "chat:owner"
	a := c.As(caller).(*api)
	if _, err := a.authorizeModelControl(context.Background(), target, control.ModelSet); err != nil {
		t.Fatal(err)
	}
	// Reassign the former owner's chat identity without rebuilding the API.
	c.People = people.New([]people.Person{{Name: "member", IDs: []string{"chat:owner"}}}, "owner", map[string][]string{"scope": {"member"}})
	if _, err := a.authorizeModelControl(context.Background(), target, control.ModelSet); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cached caller retained old identity: %v", err)
	}
	c, caller, target = modelAuthorityFixture()
	a = c.As(caller).(*api)
	for _, kind := range []control.ModelTargetKind{control.ModelExistingThread, control.ModelSupervisorDefault, "future-target"} {
		target.Kind = kind
		if _, err := a.authorizeModelControl(context.Background(), target, control.ModelRead); !errors.Is(err, control.ErrNotSupported) {
			t.Fatalf("unimplemented target %q is not closed: %v", kind, err)
		}
	}
	target.Kind = control.ModelOrdinaryDefault
	if _, err := a.authorizeModelControl(context.Background(), target, "future-action"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown action: %v", err)
	}
	delete(c.Scopes, target.Scope)
	if _, err := a.authorizeModelControl(context.Background(), target, control.ModelSet); !errors.Is(err, ErrDisabled) {
		t.Fatalf("removed scope: %v", err)
	}
}
