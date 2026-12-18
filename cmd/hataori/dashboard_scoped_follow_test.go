package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// The read-only dashboard, driven by the real server, as Appendix E asks:
// a thread in the caller's scopes is in the tree and in the Overview's
// "All threads" table, and each follows its state and its last output
// within two seconds of the event; a thread outside those scopes is never
// sent to the page.
func TestDashboardScopedTreeAndOverviewFollowEvents(t *testing.T) {
	root := terminalRoot(t) // the fake agent in terminals; the page's caller sees scope s
	runDaemon(t, root)
	c, err := wire.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	repo := bareRepo(t)

	// Synthetic markers, each unique to this run and none inside another.
	nonce := strconv.FormatInt(time.Now().UnixNano(), 36)
	firstMark := "scoped-in-first-" + nonce
	treeMark := "scoped-in-tree-" + nonce
	tableMark := "scoped-in-table-" + nonce
	outMark := "scoped-out-" + nonce

	in, err := c.Start(ctx, control.StartRequest{Key: "k-in", Scope: "s", Thread: "in", Repo: repo, Input: control.Input{Text: "reply " + firstMark}})
	if err != nil {
		t.Fatal(err)
	}
	// The thread outside the caller's scopes has the marker in its title
	// (its first input) and in its last output.
	out, err := c.Start(ctx, control.StartRequest{Key: "k-out", Scope: "x", Thread: "out", Repo: repo, Input: control.Input{Text: "reply " + outMark}})
	if err != nil {
		t.Fatal(err)
	}
	info := func(id control.ThreadID) control.ThreadInfo {
		t.Helper()
		d, err := c.Thread(ctx, id, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return d.ThreadInfo
	}
	eventually(t, "the threads to settle", 20*time.Second, func() bool {
		a, b := info(in), info(out)
		return a.State == control.Idle && a.Last == firstMark && b.State == control.Idle && b.Last == outMark
	})
	if x := info(out); !strings.Contains(x.Title, outMark) || x.Scope != "x" {
		t.Fatalf("the out-of-scope thread does not carry its marker in scope x: the check would test nothing: %+v", x)
	}
	n := int64(in)

	b := newBrowser(t)
	link, err := c.SignInLink(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	b.call("Page.navigate", map[string]any{"url": link})
	row := fmt.Sprintf(`[data-section=threads] .row[data-thread="%d"]`, n)
	b.until("the in-scope thread in the tree", fmt.Sprintf(`document.querySelector(%q)?.querySelector('.line2 .last')?.textContent === %q`, row, firstMark))
	b.click(`[data-density=normal]`)
	b.until("the normal density with the row's second line", fmt.Sprintf(
		`getComputedStyle(document.querySelector(%q).querySelector('.line2')).display !== 'none'`, row))

	// absent fails the test when the out-of-scope thread's marker is
	// anywhere in the page.
	absent := func(where string) {
		t.Helper()
		var found bool
		b.eval(fmt.Sprintf(`document.documentElement.outerHTML.includes(%q)`, outMark), &found)
		if found {
			t.Fatalf("%s: the page holds the marker of the thread outside the caller's scopes", where)
		}
	}
	absent("the tree")

	// eventTime is the time of the latest event of the in-scope thread
	// that match accepts, after the time given.
	eventTime := func(what string, after time.Time, match func(kind string, data map[string]any) bool) time.Time {
		t.Helper()
		_, events, _ := cli(t, "events", "--root", root)
		var at time.Time
		for _, e := range lines(t, events) {
			if e["thread"] != float64(n) {
				continue
			}
			d, _ := e["data"].(map[string]any)
			kind, _ := e["kind"].(string)
			if !match(kind, d) {
				continue
			}
			if tm, err := time.Parse(time.RFC3339Nano, e["time"].(string)); err == nil && tm.After(after) {
				at = tm
			}
		}
		if at.IsZero() {
			t.Fatalf("no event of %s after %v", what, after)
		}
		return at
	}
	stateEvent := func(to control.State) func(string, map[string]any) bool {
		return func(kind string, d map[string]any) bool { return kind == "state" && d["to"] == string(to) }
	}
	textEvent := func(mark string) func(string, map[string]any) bool {
		return func(kind string, d map[string]any) bool {
			s, _ := d["text"].(string)
			return kind == "text" && strings.Contains(s, mark)
		}
	}
	within := func(what string, seen, at time.Time) {
		t.Helper()
		lag := seen.Sub(at)
		t.Logf("%s: %v after the event", what, lag)
		if lag > 2*time.Second {
			t.Fatalf("%s %v after the event, more than 2s", what, lag)
		}
	}

	// 1. The tree: a turn that says the marker, then runs a tool, so the
	// thread is running while its last output is the marker. The state and
	// the last output are each timed on their own.
	before := time.Now().Add(-time.Second)
	if err := c.Send(ctx, in, "k-tree", control.Input{Text: "reply " + treeMark + "\ntool long 5s"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	var stateSeen, lastSeen time.Time
	for deadline := time.Now().Add(15 * time.Second); stateSeen.IsZero() || lastSeen.IsZero(); time.Sleep(20 * time.Millisecond) {
		var page struct {
			State, Last string
			Out         bool
		}
		b.eval(fmt.Sprintf(`(() => {
			const r = document.querySelector(%q);
			return {state: r?.dataset.state ?? '', last: r?.querySelector('.line2 .last')?.textContent ?? '',
				out: document.documentElement.outerHTML.includes(%q)};
		})()`, row, outMark), &page)
		now := time.Now()
		if page.Out {
			t.Fatal("the tree: the page holds the marker of the thread outside the caller's scopes")
		}
		if stateSeen.IsZero() && page.State == string(control.Running) {
			stateSeen = now
		}
		if lastSeen.IsZero() && page.Last == treeMark {
			lastSeen = now
		}
		if (stateSeen.IsZero() || lastSeen.IsZero()) && now.After(deadline) {
			t.Fatalf("the tree's row never showed running and the new last output: %+v", page)
		}
	}
	within("the tree's row showed running", stateSeen, eventTime("the state to running", before, stateEvent(control.Running)))
	within("the tree's row showed the new last output", lastSeen, eventTime("the text with the tree's marker", before, textEvent(treeMark)))
	absent("the tree")

	// 2. The Overview's "All threads" table, once the turn has ended.
	eventually(t, "the tree's turn to end", 20*time.Second, func() bool { return info(in).State == control.Idle })
	b.click(`[data-app-view=overview]`)
	b.click(`[data-overview-technical]`)
	cell := fmt.Sprintf(`.all-threads tr[data-thread="%d"] td[data-col=last]`, n)
	b.until("the in-scope thread's row in the table", fmt.Sprintf(`document.querySelector(%q)?.textContent === %q`, cell, treeMark))
	absent("the Overview")
	before = time.Now().Add(-time.Second)
	if err := c.Send(ctx, in, "k-table", control.Input{Text: "reply " + tableMark}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	var cellSeen time.Time
	for deadline := time.Now().Add(15 * time.Second); cellSeen.IsZero(); time.Sleep(20 * time.Millisecond) {
		var page struct {
			Last string
			Out  bool
		}
		b.eval(fmt.Sprintf(`({last: document.querySelector(%q)?.textContent ?? '', out: document.documentElement.outerHTML.includes(%q)})`, cell, outMark), &page)
		now := time.Now()
		if page.Out {
			t.Fatal("the Overview: the page holds the marker of the thread outside the caller's scopes")
		}
		if page.Last == tableMark {
			cellSeen = now
		}
		if cellSeen.IsZero() && now.After(deadline) {
			t.Fatalf("the table's row never showed the new last output: %+v", page)
		}
	}
	within("the table's row showed the new last output", cellSeen, eventTime("the text with the table's marker", before, textEvent(tableMark)))
	absent("the Overview")
}
