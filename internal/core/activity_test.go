package core

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

func TestActivityTextRightsAcrossEveryEventRead(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	id, sid := f.running(t, "activity")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.ToolStarted, ID: "t", Tool: "shell", Activity: "private-detail"})
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.ToolEnded, ID: "t", Tool: "shell", Activity: "private-detail"})
	for _, noText := range []bool{false, true} {
		api := f.core.As(control.Caller{Principal: "plugin", Scopes: []string{"s"}, May: control.OpRead, NoText: noText})
		check := func(events []control.Event) {
			t.Helper()
			n := 0
			for _, e := range events {
				if e.Kind != "tool_started" && e.Kind != "tool_ended" {
					continue
				}
				n++
				if strings.Contains(string(e.Data), "private-detail") == noText {
					t.Fatalf("text right bypass: %s", e.Data)
				}
			}
			if n != 2 {
				t.Fatalf("missing tools: %d", n)
			}
		}
		d, err := api.Thread(context.Background(), id, 0, control.MaxEvents)
		if err != nil {
			t.Fatal(err)
		}
		check(d.Events)
		events, err := api.ThreadEvents(context.Background(), id, 0, control.MaxEvents)
		if err != nil {
			t.Fatal(err)
		}
		check(events)
		ctx, cancel := context.WithCancel(context.Background())
		stream, err := api.Events(ctx, control.Filter{Thread: id}, 0)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		events = nil
		for e := range stream {
			if e.Kind == control.CaughtUp {
				break
			}
			events = append(events, e)
		}
		cancel()
		for range stream {
		}
		check(events)
	}
}
