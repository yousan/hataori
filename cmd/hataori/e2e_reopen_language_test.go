package main

import (
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// A thread of a scope whose language is ja, attached on a second surface
// through the scope's show_in, gets the reopened line in Japanese in both
// links: the second surface's front end follows the language of the
// thread's scope, which is another client's (#2017).
func TestReopenedLineFollowsTheScopeLanguageInAnotherClientsLink(t *testing.T) {
	t.Parallel()
	var two *fakesurface.Driver
	r := newReopenRoot(t, func(cfg map[string]any) {
		root := cfg["drivers"].(map[string]any)[fakeSurface].(map[string]any)["id"].(string)
		two = fakesurface.New()
		drivers.Store(root+"/two", two)
		t.Cleanup(func() { drivers.Delete(root + "/two") })
		cfg["owner"] = ownerPerson
		cfg["people"] = []map[string]any{
			{"name": ownerPerson, "ids": []string{fakeSurface + ":" + e2eOwner, secondSurface + ":" + e2eOwner}},
			{"name": "dispatch", "ids": []string{fakeSurface + ":" + e2eHook}},
		}
		cfg["scopes"] = []map[string]any{
			{"key": "c1", "client": fakeSurface, "enabled": true, "people": []string{"dispatch"}, "language": "ja",
				"show_in": []string{secondSurface + ":d1"}},
			{"key": "d1", "client": secondSurface, "enabled": true},
		}
		cfg["drivers"].(map[string]any)[secondSurface] = map[string]any{"id": root + "/two"}
	})
	eventually(t, "the second driver to connect", r.within(10*time.Second), two.Connected)
	time.Sleep(20 * time.Millisecond)
	th, _, _ := r.idleThread(t, 0, "first")
	num := numberOf(t, r.root, th)

	d1 := surface.Conversation{Channel: "d1"}
	two.InjectCommand(d1, fakesurface.Person(e2eOwner), "attach", surface.Arg{Name: "number", Value: num})
	var there surface.Conversation
	eventually(t, "the attached thread", r.within(15*time.Second), func() bool {
		o := opened(two, d1)
		if len(o) == 1 {
			there = o[0]
		}
		return len(o) == 1
	})
	eventually(t, "the second link", r.within(15*time.Second), func() bool { return len(linksOf(t, r.root, num)) == 2 })

	if code, _, errOut := cli(t, "close", "--root", r.root, num); code != 0 {
		t.Fatalf("hataori close: %d %q", code, errOut)
	}
	if got := r.reopen(t, num); got["workspace"] != "kept" || got["conversation"] != "resume" {
		t.Fatalf("hataori reopen printed %v", got)
	}
	const reopened = "開き直しました。"
	r.posted(t, th, reopened)
	eventually(t, "the reopened line in the second surface's link", r.within(15*time.Second), func() bool {
		return posts(two, there, reopened) == 1
	})
	for name, c := range map[string]struct {
		d    *fakesurface.Driver
		conv surface.Conversation
	}{"first": {r.driver, th}, "second": {two, there}} {
		if n := posts(c.d, c.conv, chat.ReopenedLine); n != 0 {
			t.Errorf("the %s surface's link got the English reopened line %d time(s)", name, n)
		}
	}
}
