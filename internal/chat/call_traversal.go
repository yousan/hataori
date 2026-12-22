package chat

import (
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// callTraversal reduces normalized history pages. It makes no service calls and
// grants no permission: the caller supplies an already served channel and must
// independently authorize every read. It retains references/cursors, never bodies.
// Budgets reserve the requested page capacity, including omitted service notices
// and empty pages. This conservative accounting bounds work even when a normalized
// MessagePage does not report how many service notices were omitted.
type callTraversal struct {
	channel                       string
	linked                        map[surface.Conversation]bool
	seen                          map[surface.Conversation]bool
	messages                      map[string]bool
	threadsLeft, messagesLeft     int
	archived, threadsDone         bool
	threadCursor, messageCursor   string
	threadCursors, messageCursors map[string]bool
	pending                       []surface.Conversation
	request                       callTraversalRead
	waiting                       bool
	status                        callTraversalStatus
}

type callTraversalRead struct {
	Conv         surface.Conversation
	Threads      bool
	ThreadQuery  surface.ThreadQuery
	MessageQuery surface.MessageQuery
}

type callTraversalStatus struct {
	Exhausted  bool
	Unsearched bool
	Discard    bool   // all earlier deltas must be discarded after unsafe, invalid or stalled input
	Reason     string // empty while running; exhausted, thread_budget, message_budget, read_failed, unsafe, progress, invalid
}

// Deltas are tentative references, never authorization to read or dispatch.
// On status.Discard the caller must discard ALL deltas from this traversal,
// including earlier pages that appeared public before a contradictory observation.
type callTraversalDelta struct {
	Candidates []surface.Conversation
	Messages   []surface.MessageRef
}

func newCallTraversal(channel string, linked []surface.Conversation, threads, messages int) (*callTraversal, error) {
	if channel == "" || threads <= 0 || messages <= 0 {
		return nil, errors.New("chat: invalid call traversal inputs")
	}
	t := &callTraversal{channel: channel, threadsLeft: threads, messagesLeft: messages, status: callTraversalStatus{Unsearched: true},
		linked: make(map[surface.Conversation]bool), seen: make(map[surface.Conversation]bool),
		threadCursors: make(map[string]bool), messageCursors: make(map[string]bool), messages: make(map[string]bool)}
	for _, conv := range linked {
		if conv.Channel == channel {
			t.linked[conv] = true
		}
	}
	return t, nil
}

// next reserves at most pageSize (1..100) places in the next read. A repeated
// next before reducing its response returns the same request. No budget is spent
// until a response is reduced or readFailed is called. Execute an outstanding
// request only once; report every read error with readFailed. The caller must
// stop when ok is false.
func (t *callTraversal) next(pageSize int) (read callTraversalRead, ok bool) {
	if t.status.Reason != "" {
		return read, false
	}
	if pageSize < 1 || pageSize > 100 {
		t.stop("invalid")
		return read, false
	}
	if t.waiting {
		return t.request, true
	}
	if len(t.pending) != 0 {
		if t.messagesLeft == 0 {
			t.stop("message_budget")
			return read, false
		}
		read = callTraversalRead{Conv: t.pending[0], MessageQuery: surface.MessageQuery{Before: t.messageCursor, Limit: min(pageSize, t.messagesLeft)}}
	} else {
		if t.threadsDone {
			t.status = callTraversalStatus{Exhausted: true, Reason: "exhausted"}
			return read, false
		}
		if t.threadsLeft == 0 {
			t.stop("thread_budget")
			return read, false
		}
		read = callTraversalRead{Conv: surface.Conversation{Channel: t.channel}, Threads: true,
			ThreadQuery: surface.ThreadQuery{Archived: t.archived, Before: t.threadCursor, Limit: min(pageSize, t.threadsLeft)}}
	}
	t.request, t.waiting = read, true
	return read, true
}

func (t *callTraversal) stop(reason string) {
	t.status = callTraversalStatus{Unsearched: true, Discard: reason == "unsafe" || reason == "invalid" || reason == "progress", Reason: reason}
	t.waiting = false
}

// readFailed ends an outstanding read without retaining its error or retrying.
// The attempted capacity counts even when no normalized response was produced.
func (t *callTraversal) readFailed() {
	if t.status.Reason != "" {
		return
	}
	if !t.waiting {
		t.stop("invalid")
		return
	}
	if t.request.Threads {
		t.threadsLeft -= t.request.ThreadQuery.Limit
	} else {
		t.messagesLeft -= t.request.MessageQuery.Limit
	}
	t.stop("read_failed")
}

// threadPage validates the complete page before selecting any candidate. Linked
// threads and duplicate observations consume budget but are never selected twice.
func (t *callTraversal) threadPage(page surface.ThreadPage) callTraversalDelta {
	var out callTraversalDelta
	if t.status.Reason != "" {
		return out
	}
	if !t.waiting || !t.request.Threads {
		t.stop("invalid")
		return out
	}
	q := t.request.ThreadQuery
	t.waiting = false
	t.threadsLeft -= q.Limit
	if len(page.Threads) > q.Limit {
		t.stop("invalid")
		return out
	}
	for _, thread := range page.Threads {
		if thread.Conv.Channel != t.channel || thread.Conv.Thread == "" || thread.Type != surface.PublicThread {
			t.stop("unsafe")
			return out
		}
	}
	if page.Next != "" && (page.Next == q.Before || t.threadCursors[page.Next]) {
		t.stop("progress")
		return out
	}
	if page.Next != "" {
		t.threadCursors[page.Next] = true
	}
	for _, thread := range page.Threads {
		conv := thread.Conv
		if t.seen[conv] || t.linked[conv] {
			continue
		}
		t.seen[conv] = true
		t.pending = append(t.pending, conv)
		out.Candidates = append(out.Candidates, conv)
	}
	t.threadCursor = page.Next
	if page.Next == "" {
		if t.archived {
			t.threadsDone = true
		} else {
			t.archived = true
			t.threadCursors = make(map[string]bool)
		}
	}
	return out
}

// messagePage returns references only. Before traverses history without ordering
// opaque IDs; the caller remains responsible for later call handling order.
func (t *callTraversal) messagePage(page surface.MessagePage) callTraversalDelta {
	var out callTraversalDelta
	if t.status.Reason != "" {
		return out
	}
	if !t.waiting || t.request.Threads {
		t.stop("invalid")
		return out
	}
	q, conv := t.request.MessageQuery, t.request.Conv
	t.waiting = false
	t.messagesLeft -= q.Limit
	if len(page.Messages) > q.Limit {
		t.stop("invalid")
		return out
	}
	if page.Type != surface.PublicThread {
		t.stop("unsafe")
		return out
	}
	for _, message := range page.Messages {
		if message.Ref.Conv != conv || message.Ref.ID == "" || message.Type != surface.PublicThread {
			t.stop("unsafe")
			return out
		}
	}
	if page.Before != "" && (page.Before == q.Before || t.messageCursors[page.Before]) {
		t.stop("progress")
		return out
	}
	if page.Before != "" {
		t.messageCursors[page.Before] = true
	}
	for _, message := range page.Messages {
		if !t.messages[message.Ref.ID] {
			out.Messages = append(out.Messages, message.Ref)
			t.messages[message.Ref.ID] = true
		}
	}
	t.messageCursor = page.Before
	if page.Before == "" {
		t.pending = t.pending[1:]
		t.messageCursor = ""
		t.messageCursors = make(map[string]bool)
		t.messages = make(map[string]bool)
	}
	return out
}
