package core

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

func TestChannelDisplayNameRetainsSettingAuthority(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	f.core.ObserveChannelNames(t.Context())
	owner := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}
	settings := f.core.As(owner).(control.ChannelNameSettings)
	initial, err := settings.ChannelName(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := settings.SetChannelName(t.Context(), "s", initial.Version, "Private owner label")
	if err != nil {
		t.Fatal(err)
	}
	var captured bytes.Buffer
	f.core.Log = slog.New(slog.NewTextHandler(&captured, nil))
	for _, tc := range []struct {
		name   string
		mutate func(*control.Caller)
	}{
		{"non-owner", func(c *control.Caller) { c.Principal = "other" }},
		{"guest", func(c *control.Caller) { c.Principal = "" }},
		{"out-of-scope", func(c *control.Caller) { c.Scopes = []string{"off"} }},
		{"no-read-permission", func(c *control.Caller) { c.May = 0 }},
		{"chat-origin", func(c *control.Caller) { c.From = "chat:agent" }},
		{"plugin", func(c *control.Caller) { c.Via = "plugin" }},
		{"native", func(c *control.Caller) { c.Via = "native" }},
		{"no-text", func(c *control.Caller) { c.NoText = true }},
		{"proposal", func(c *control.Caller) { c.Propose = true }},
		{"list-only-grant", func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Scopes"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := owner
			tc.mutate(&caller)
			a := f.core.As(caller)
			captured.Reset()
			name, err := a.(control.ChannelNameProjection).ChannelDisplayName(t.Context(), "s")
			if err != nil || name != "" || captured.Len() != 0 {
				t.Errorf("ineligible projection = %q, %v; log: %s", name, err, &captured)
			}
			// Optional projection must not grant or mute explicit operations.
			settings := a.(control.ChannelNameSettings)
			if _, err := settings.ChannelName(t.Context(), "s"); !errors.Is(err, control.ErrForbidden) {
				t.Errorf("explicit read = %v", err)
			}
			if _, err := settings.SetChannelName(t.Context(), "s", saved.Version, "Denied"); !errors.Is(err, control.ErrForbidden) {
				t.Errorf("explicit write = %v", err)
			}
			if strings.Count(captured.String(), `msg="control call refused"`) != 2 {
				t.Errorf("explicit refusals were not both logged: %s", &captured)
			}
		})
	}
	readOnly := owner
	readOnly.May = control.OpRead
	readOnly.Limit = &control.Limit{Operations: []string{"ChannelName"}}
	projection := f.core.As(readOnly).(control.ChannelNameProjection)
	if name, err := projection.ChannelDisplayName(t.Context(), "s"); err != nil || name != saved.Name {
		t.Fatalf("authorized projection = %q, %v", name, err)
	}
	// An already obtained interface is not enduring authority after an owner
	// change, and the optional read must remain safe with no people registry.
	for _, registry := range []*people.Directory{people.New(nil, "replacement", nil), nil} {
		f.core.People = registry
		captured.Reset()
		if name, err := projection.ChannelDisplayName(t.Context(), "s"); err != nil || name != "" || captured.Len() != 0 {
			t.Fatalf("stale authority projected %q, %v; log: %s", name, err, &captured)
		}
	}
}
