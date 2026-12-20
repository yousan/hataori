package main

import (
	"context"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// Real control connections and a fake agent verify config-to-front-end wiring
// through a completed person-initiated turn, with no provider or tmux runtime.
func TestUnmentionedSupervisorConversationFromConfig(t *testing.T) {
	f := newSvTalks(t, "", func(cfg map[string]any) {
		for _, sc := range cfg["scopes"].([]map[string]any) {
			if sc["key"] == "c1" {
				sc["supervisor"].(map[string]any)["require_mention"] = false
			}
		}
	})
	in := f.wt.r.driver.Inject(surface.Conversation{Channel: "c1"}, fakesurface.Person(svCaller), "reply unmentioned")
	var id control.ThreadID
	eventually(t, "unmentioned conversation", f.wt.r.within(15*time.Second), func() bool {
		ts, err := f.owner.Threads(context.Background(), control.Filter{Scope: "c1"})
		if err != nil {
			return false
		}
		for _, th := range ts {
			if th.Kind == control.KindConversation && th.Title == "reply unmentioned" {
				id = th.ID
				return true
			}
		}
		return false
	})
	f.wt.ended(t, id, 1)
	ts, err := f.owner.Threads(t.Context(), control.Filter{Thread: id})
	if err != nil || len(ts) != 1 || len(ts[0].Links) != 1 {
		t.Fatalf("conversation %+v, %v", ts, err)
	}
	conv := surface.Conversation{Channel: ts[0].Links[0].Channel, Thread: ts[0].Links[0].Thread}
	f.wt.r.postedWith(t, conv, "unmentioned")
	if es := threadEvents(t, f.owner, id, "input"); len(es) != 1 {
		t.Fatalf("inputs for %s: %+v", in.Ref.ID, es)
	}
}
