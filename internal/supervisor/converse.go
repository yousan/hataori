package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// A Call asks the supervisor of a scope for a conversation (design, section
// 7.1, "Conversations in any chat thread"): a message by which a person
// spoke to it.
type Call struct {
	Scope string
	// Thread is the conversation of the scope's own channel the message was
	// written in, which is linked to the new thread; empty for a message in
	// the channel itself, on which the scope's owner opens one
	// (control.ScopeOwner.NewThread, with Key).
	Thread string
	Key    string // the message's id: the same one starts nothing twice
	// From is who wrote the message, as Caller.From: "<client>:<id>". A
	// message of a bot or a webhook is no call, also when the config lists
	// its id (design, section 5.2): that is the front end's to see, since
	// the id alone does not tell.
	From string
	// Text is what was written, with the mention of hataori's own account
	// taken out by the front end, which alone knows how its service writes
	// one. Its first line is the thread's title.
	Text string
	// Time is the service's message timestamp. A call redirected to a
	// conversation linked meanwhile must still respect that link's input
	// boundary. A missing timestamp cannot admit pre-link input.
	Time time.Time
	// Outside is daemon-owned provenance for the context given with Text.
	Outside []control.OutsideText
}

// ErrNoConversations is returned by Converse for a scope in which none
// starts: one that names no supervisor, or has "conversations": false.
var ErrNoConversations = errors.New("no conversation with a supervisor starts in this scope")

// firstConversationInput makes an empty first call explicit for a new or
// replacement session. Calls currently carry no earlier chat messages.
// The short first line is also the title when a chat thread is opened.
func firstConversationInput(text string) string {
	if strings.TrimSpace(text) == "" {
		return "Conversation without context\nThe calling message has no text, and no earlier messages from this chat thread were supplied."
	}
	return text
}

// Retry is the chat front end's failed-conversation launch callback. The
// replacement gets the new call as its first input, with the same caller
// checks as Core.RetryConversation.
func (s *Sessions) Retry(ctx context.Context, scope string, id control.ThreadID, key, from string, in control.Input) error {
	in.Text = firstConversationInput(in.Text)
	return s.Core.RetryConversation(ctx, control.Caller{From: from, Scopes: []string{scope}, May: control.OpRead | control.OpStart}, id, key, in)
}

// Converse starts a conversation with the supervisor of c.Scope: a thread
// of the kind control.KindConversation, in the scope's directory, with what
// the supervisor's own thread has (Confine, Config) and a token of its own,
// bound to the new thread. c.From starts it, so the core decides, as of any
// start, before a thread, a chat thread or a directory exists: a guest's
// call makes nothing and gives one log line. A call made before returns its
// thread. A thread whose session failed to start is returned with the error,
// and so is the thread of another kind whose key c.Key is, with
// core.ErrKindKey: no conversation is made then.
//
// It is for the daemon's own chat front ends; no socket reaches it.
func (s *Sessions) Converse(ctx context.Context, c Call) (control.ThreadID, error) {
	sv, ok := s.Scopes[c.Scope]
	if !ok || !sv.Conversations {
		reason := "the scope names no supervisor"
		if ok {
			reason = "the scope's supervisor has conversations turned off"
		}
		s.Log.Warn("conversation refused", "scope", c.Scope, "from", c.From, "reason", reason)
		return 0, fmt.Errorf("supervisor: scope %q: %w", c.Scope, ErrNoConversations)
	}
	if c.Key == "" {
		return 0, fmt.Errorf("supervisor: scope %q: a call without a key", c.Scope)
	}
	caller := control.Caller{From: c.From, Scopes: []string{c.Scope}, May: control.OpRead | control.OpStart}
	if err := s.Core.CheckConversationCall(caller, c.Scope); err != nil {
		return 0, err
	}
	var started int
	if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ?`, "start:"+c.Scope+"\x00"+c.Key).Scan(&started); err != nil {
		return 0, err
	}
	if c.Thread != "" && started == 0 {
		link := control.LinkRef{Client: s.Core.Scopes[c.Scope].Owner, Channel: c.Scope, Thread: c.Thread}
		threads, err := s.Core.As(caller).Threads(ctx, control.Filter{Link: &link})
		if err != nil {
			return 0, err
		}
		if len(threads) > 0 {
			t := threads[0]
			if t.Kind != control.KindConversation {
				return t.ID, core.ErrKindKey
			}
			var since int64
			if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT since FROM links WHERE thread_id = ? AND client = ? AND channel = ? AND thread = ?`,
				int64(t.ID), link.Client, link.Channel, link.Thread).Scan(&since); err != nil {
				return 0, err
			}
			if since > 0 && c.Time.UnixMilli() < since {
				return t.ID, nil
			}
			var retried int
			if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ?`, "retry:"+c.Scope+"\x00"+c.Key).Scan(&retried); err != nil {
				return 0, err
			}
			if retried > 0 {
				return t.ID, nil
			}
			if t.State == control.Failed {
				return t.ID, s.Retry(ctx, c.Scope, t.ID, c.Key, c.From, control.Input{Text: c.Text, Link: &link, Outside: c.Outside})
			}
			return t.ID, s.Core.As(control.Caller{From: c.From, Scopes: []string{c.Scope}, May: control.OpRead | control.OpSend}).Send(ctx, t.ID, c.Key, control.Input{Text: c.Text, Link: &link, Outside: c.Outside}, control.Deliver)
		}
	}
	dir := func(ctx context.Context) (string, error) { return s.Dir(ctx, c.Scope) }
	return s.Core.StartConfined(ctx, caller, control.StartRequest{Key: c.Key, Scope: c.Scope, Thread: c.Thread, Agent: sv.Agent,
		Input: control.Input{Text: firstConversationInput(c.Text), Outside: c.Outside}, Model: sv.Model, Effort: cmp.Or(sv.Effort, DefaultEffort), Since: c.Time},
		control.KindConversation, core.Dir(dir))
}
