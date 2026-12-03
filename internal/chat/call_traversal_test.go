package chat

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized-policy tests over typed values, not service payloads.
func traversalFixture(t *testing.T, threads, messages int, linked ...surface.Conversation) *callTraversal {
	t.Helper()
	scan, err := newCallTraversal("served", linked, threads, messages)
	if err != nil {
		t.Fatal(err)
	}
	return scan
}
func traversalThread(id string, archived bool) surface.ChatThread {
	return surface.ChatThread{Conv: surface.Conversation{Channel: "served", Thread: id}, Type: surface.PublicThread, Archived: archived}
}
func traversalRead(t *testing.T, scan *callTraversal, size int, threads bool) callTraversalRead {
	t.Helper()
	read, ok := scan.next(size)
	if !ok || read.Threads != threads {
		t.Fatalf("read = %+v, %v; status = %+v", read, ok, scan.status)
	}
	return read
}
func traversalStopped(t *testing.T, scan *callTraversal, reason string) {
	t.Helper()
	if _, ok := scan.next(1); ok {
		t.Fatal("stopped traversal returned a read")
	}
	if scan.status.Discard != (reason == "unsafe" || reason == "invalid" || reason == "progress") {
		t.Fatalf("discard = %v for %s", scan.status.Discard, reason)
	}
	if scan.status.Reason != reason || scan.status.Exhausted != (reason == "exhausted") || scan.status.Unsearched != (reason != "exhausted") {
		t.Fatalf("status = %+v, want %s", scan.status, reason)
	}
}

func TestCallTraversalActiveArchivedLinkedAndDuplicates(t *testing.T) {
	a, b := traversalThread("a", false), traversalThread("b", true)
	linked := traversalThread("linked", false)
	scan := traversalFixture(t, 8, 4, linked.Conv, surface.Conversation{Channel: "elsewhere", Thread: "a"})
	if !scan.status.Unsearched {
		t.Fatal("new scan must report unsearched work")
	}
	first := traversalRead(t, scan, 3, true)
	if first.ThreadQuery.Archived || first.Conv.Channel != "served" {
		t.Fatal(first)
	}
	if again, ok := scan.next(1); !ok || again != first {
		t.Fatal("outstanding request changed")
	}
	delta := scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a, linked, a}})
	if !reflect.DeepEqual(delta.Candidates, []surface.Conversation{a.Conv}) {
		t.Fatal(delta)
	}
	read := traversalRead(t, scan, 1, false)
	if read.Conv != a.Conv {
		t.Fatal(read)
	}
	msg := surface.HistoryMessage{Ref: surface.MessageRef{Conv: a.Conv, ID: "same-id"}, Type: surface.PublicThread, Text: "discarded body"}
	delta = scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg}, Before: "z"})
	if !reflect.DeepEqual(delta.Messages, []surface.MessageRef{msg.Ref}) {
		t.Fatal(delta)
	}
	read = traversalRead(t, scan, 1, false)
	if read.MessageQuery.Before != "z" {
		t.Fatal(read)
	}
	delta = scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg}})
	if len(delta.Messages) != 0 {
		t.Fatal("duplicate message selected")
	}
	read = traversalRead(t, scan, 3, true)
	if !read.ThreadQuery.Archived || read.ThreadQuery.Before != "" {
		t.Fatal(read)
	}
	delta = scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a, b, linked}})
	if !reflect.DeepEqual(delta.Candidates, []surface.Conversation{b.Conv}) {
		t.Fatal(delta)
	}
	read = traversalRead(t, scan, 2, false)
	if read.Conv != b.Conv {
		t.Fatal(read)
	}
	msg.Ref.Conv = b.Conv // The same message ID in another thread is independent.
	delta = scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg}})
	if len(delta.Messages) != 1 {
		t.Fatal(delta)
	}
	traversalStopped(t, scan, "exhausted")
}

func TestCallTraversalEmptyPagesAndOpaqueContinuation(t *testing.T) {
	scan := traversalFixture(t, 5, 3)
	for _, cursor := range []string{"z", "a"} {
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{Next: cursor})
	}
	read := traversalRead(t, scan, 1, true)
	if read.ThreadQuery.Before != "a" {
		t.Fatal(read)
	}
	a := traversalThread("opaque-thread", true)
	scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
	for _, cursor := range []string{"z", "a", ""} {
		traversalRead(t, scan, 1, false)
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Before: cursor})
	}
	read = traversalRead(t, scan, 1, true)
	if !read.ThreadQuery.Archived {
		t.Fatal(read)
	}
	scan.threadPage(surface.ThreadPage{})
	traversalStopped(t, scan, "exhausted")
}

func TestCallTraversalBudgets(t *testing.T) {
	t.Run("threads", func(t *testing.T) {
		scan := traversalFixture(t, 2, 5)
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{Next: "one"})
		read := traversalRead(t, scan, 100, true)
		if read.ThreadQuery.Limit != 1 {
			t.Fatal(read)
		}
		scan.threadPage(surface.ThreadPage{Next: "two"})
		traversalStopped(t, scan, "thread_budget")
	})
	t.Run("messages", func(t *testing.T) {
		scan := traversalFixture(t, 2, 2)
		a := traversalThread("a", false)
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
		for _, cursor := range []string{"one", "two"} {
			read := traversalRead(t, scan, 1, false)
			if read.MessageQuery.Limit != 1 {
				t.Fatal(read)
			}
			scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Before: cursor})
		}
		traversalStopped(t, scan, "message_budget")
	})
	t.Run("omitted-notices-reserve-capacity", func(t *testing.T) {
		scan := traversalFixture(t, 2, 3)
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}})
		read := traversalRead(t, scan, 100, false)
		if read.MessageQuery.Limit != 3 {
			t.Fatal(read)
		}
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Before: "notices"})
		traversalStopped(t, scan, "message_budget")
	})
	t.Run("exact-thread-boundary-still-drains-candidate", func(t *testing.T) {
		scan := traversalFixture(t, 1, 1)
		traversalRead(t, scan, 100, true)
		scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}})
		traversalRead(t, scan, 100, false)
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread})
		traversalStopped(t, scan, "thread_budget") // Archived listing remains unsearched.
	})
	t.Run("exact-completion", func(t *testing.T) {
		scan := traversalFixture(t, 2, 1)
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{})
		traversalRead(t, scan, 1, true)
		scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", true)}})
		traversalRead(t, scan, 1, false)
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread})
		traversalStopped(t, scan, "exhausted")
	})
}

func TestCallTraversalRejectsUnsafeThreads(t *testing.T) {
	for _, name := range []string{"foreign", "private", "unknown", "channel"} {
		t.Run(name, func(t *testing.T) {
			scan := traversalFixture(t, 5, 5)
			bad := traversalThread("bad", false)
			switch name {
			case "foreign":
				bad.Conv.Channel = "other"
			case "private":
				bad.Type = surface.PrivateThread
			case "unknown":
				bad.Type = ""
			case "channel":
				bad.Conv.Thread = ""
			}
			traversalRead(t, scan, 2, true)
			delta := scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("good", false), bad}})
			if len(delta.Candidates) != 0 {
				t.Fatal("unsafe page partially selected")
			}
			traversalStopped(t, scan, "unsafe")
			if delta := scan.threadPage(surface.ThreadPage{}); len(delta.Candidates) != 0 {
				t.Fatal(delta)
			}
		})
	}
}

func TestCallTraversalRejectsUnsafeMessages(t *testing.T) {
	for _, name := range []string{"foreign-channel", "foreign-thread", "private-page", "unknown-page", "private-message", "unknown-message", "missing-id"} {
		t.Run(name, func(t *testing.T) {
			scan := traversalFixture(t, 5, 5)
			a := traversalThread("a", false)
			traversalRead(t, scan, 1, true)
			scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
			traversalRead(t, scan, 2, false)
			good := surface.HistoryMessage{Ref: surface.MessageRef{Conv: a.Conv, ID: "one"}, Type: surface.PublicThread}
			bad := good
			bad.Ref.ID = "two"
			page := surface.MessagePage{Type: surface.PublicThread}
			switch name {
			case "foreign-channel":
				bad.Ref.Conv.Channel = "other"
			case "foreign-thread":
				bad.Ref.Conv.Thread = "other"
			case "private-page":
				page.Type = surface.PrivateThread
			case "unknown-page":
				page.Type = ""
			case "private-message":
				bad.Type = surface.PrivateThread
			case "unknown-message":
				bad.Type = ""
			case "missing-id":
				bad.Ref.ID = ""
			}
			page.Messages = []surface.HistoryMessage{good, bad}
			if delta := scan.messagePage(page); len(delta.Messages) != 0 {
				t.Fatal("unsafe page partially selected")
			}
			traversalStopped(t, scan, "unsafe")
		})
	}
}

func TestCallTraversalCursorCycles(t *testing.T) {
	for _, messages := range []bool{false, true} {
		for _, cycle := range [][]string{{"x", "x"}, {"x", "y", "x"}} {
			t.Run(fmt.Sprintf("messages=%v/cursors=%v", messages, cycle), func(t *testing.T) {
				scan := traversalFixture(t, 10, 10)
				if messages {
					traversalRead(t, scan, 1, true)
					scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}})
				}
				for _, cursor := range cycle {
					traversalRead(t, scan, 1, !messages)
					if messages {
						scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Before: cursor})
					} else {
						scan.threadPage(surface.ThreadPage{Next: cursor})
					}
				}
				traversalStopped(t, scan, "progress")
			})
		}
	}
}

func TestCallTraversalInvalidInputsAndOversizedPages(t *testing.T) {
	for _, budgets := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}} {
		if _, err := newCallTraversal("served", nil, budgets[0], budgets[1]); err == nil {
			t.Fatal("invalid budgets accepted")
		}
	}
	if _, err := newCallTraversal("", nil, 1, 1); err == nil {
		t.Fatal("empty served channel accepted")
	}
	for _, size := range []int{0, 101} {
		scan := traversalFixture(t, 1, 1)
		scan.next(size)
		traversalStopped(t, scan, "invalid")
	}
	scan := traversalFixture(t, 1, 1)
	scan.threadPage(surface.ThreadPage{})
	traversalStopped(t, scan, "invalid")
	scan = traversalFixture(t, 1, 1)
	traversalRead(t, scan, 1, true)
	scan.messagePage(surface.MessagePage{})
	traversalStopped(t, scan, "invalid")
	scan = traversalFixture(t, 1, 1)
	traversalRead(t, scan, 1, true)
	if delta := scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false), traversalThread("b", false)}}); len(delta.Candidates) != 0 {
		t.Fatal(delta)
	}
	traversalStopped(t, scan, "invalid")
	scan = traversalFixture(t, 1, 1)
	a := traversalThread("a", false)
	traversalRead(t, scan, 1, true)
	scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
	traversalRead(t, scan, 1, false)
	msg := surface.HistoryMessage{Ref: surface.MessageRef{Conv: a.Conv, ID: "one"}, Type: surface.PublicThread}
	if delta := scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg, msg}}); len(delta.Messages) != 0 {
		t.Fatal(delta)
	}
	traversalStopped(t, scan, "invalid")
}

func TestCallTraversalReadFailureStopsAndCharges(t *testing.T) {
	for _, messages := range []bool{false, true} {
		t.Run(fmt.Sprintf("messages=%v", messages), func(t *testing.T) {
			scan := traversalFixture(t, 5, 5)
			if messages {
				traversalRead(t, scan, 1, true)
				scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}})
			}
			traversalRead(t, scan, 2, !messages)
			scan.readFailed()
			traversalStopped(t, scan, "read_failed")
			if messages && scan.messagesLeft != 3 || !messages && scan.threadsLeft != 3 {
				t.Fatal("failed read did not consume reservation")
			}
			threadsLeft, messagesLeft := scan.threadsLeft, scan.messagesLeft
			scan.readFailed()
			if scan.threadsLeft != threadsLeft || scan.messagesLeft != messagesLeft {
				t.Fatal("late failure charged twice")
			}
		})
	}
	scan := traversalFixture(t, 1, 1)
	scan.readFailed()
	traversalStopped(t, scan, "invalid")
}

func TestCallTraversalUnsafeObservationInvalidatesEarlierDeltas(t *testing.T) {
	scan := traversalFixture(t, 4, 4)
	a := traversalThread("a", false)
	traversalRead(t, scan, 1, true)
	if delta := scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}}); len(delta.Candidates) != 1 {
		t.Fatal(delta)
	}
	traversalRead(t, scan, 1, false)
	msg := surface.HistoryMessage{Ref: surface.MessageRef{Conv: a.Conv, ID: "one"}, Type: surface.PublicThread}
	if delta := scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg}, Before: "next"}); len(delta.Messages) != 1 {
		t.Fatal(delta)
	}
	if scan.status.Discard {
		t.Fatal("valid references invalidated")
	}
	traversalRead(t, scan, 1, false)
	scan.messagePage(surface.MessagePage{Type: surface.PrivateThread})
	traversalStopped(t, scan, "unsafe")
	if !scan.status.Discard {
		t.Fatal("earlier tentative references must be discarded")
	}
}

func TestCallTraversalCursorNamespaces(t *testing.T) {
	scan := traversalFixture(t, 6, 6)
	for _, archived := range []bool{false, true} {
		read := traversalRead(t, scan, 1, true)
		if read.ThreadQuery.Archived != archived {
			t.Fatal(read)
		}
		scan.threadPage(surface.ThreadPage{Next: "reused"})
		traversalRead(t, scan, 1, true)
		a := traversalThread(fmt.Sprint(archived), archived)
		scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
		traversalRead(t, scan, 1, false)
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Before: "reused"})
		traversalRead(t, scan, 1, false)
		scan.messagePage(surface.MessagePage{Type: surface.PublicThread})
	}
	traversalStopped(t, scan, "exhausted")
}

func TestCallTraversalWrongResponseAndInvalidOutstandingSize(t *testing.T) {
	scan := traversalFixture(t, 2, 2)
	traversalRead(t, scan, 1, true)
	scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}})
	traversalRead(t, scan, 1, false)
	scan.threadPage(surface.ThreadPage{})
	traversalStopped(t, scan, "invalid")
	scan = traversalFixture(t, 2, 2)
	traversalRead(t, scan, 1, true)
	scan.next(0)
	traversalStopped(t, scan, "invalid")
}

func TestCallTraversalOversizedUnsafePageDiscardsEarlierDeltas(t *testing.T) {
	scan := traversalFixture(t, 2, 3)
	a := traversalThread("a", false)
	traversalRead(t, scan, 1, true)
	scan.threadPage(surface.ThreadPage{Threads: []surface.ChatThread{a}})
	traversalRead(t, scan, 1, false)
	msg := surface.HistoryMessage{Ref: surface.MessageRef{Conv: a.Conv, ID: "one"}, Type: surface.PublicThread}
	scan.messagePage(surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{msg}, Before: "next"})
	traversalRead(t, scan, 1, false)
	scan.messagePage(surface.MessagePage{Type: surface.PrivateThread, Messages: []surface.HistoryMessage{msg, msg}})
	traversalStopped(t, scan, "invalid")
	if !scan.status.Discard {
		t.Fatal("oversized unsafe page kept earlier references")
	}
}
