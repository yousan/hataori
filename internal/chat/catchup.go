package chat

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// Catch-up (design, section 4.4): for each enabled channel and each open
// thread, the front end keeps the cursor of the last message it handled,
// with every message before it, and after a start or a reconnect asks the
// driver for the messages after it. A message that cannot be handled
// leaves the cursor before it, and the conversation is caught up again
// later; one that is handled twice (live and caught up) is one input,
// because the core takes each message id once.
type inbound struct {
	mu        sync.Mutex
	convs     map[surface.Conversation]*sync.Mutex // one message at a time per conversation
	unwritten map[surface.MessageRef]int64         // live refs whose first durable write needs retry
	behind    map[surface.Conversation]bool        // a message failed: only catch-up moves the cursor
	// gone: the driver said the conversation no longer exists. It is not
	// caught up again while the front end runs.
	gone    map[surface.Conversation]bool
	pending chan struct{}
	// unsure: the open threads could not be listed, so every thread counts
	// as behind until they are.
	unsure bool
	// since is when the front end started (Run), or, without Run, when
	// the driver first connected: the start of a channel never read
	// before, also when storing it has to be tried again. A trigger posted
	// while the driver could not connect yet is then an order.
	since int64
}

func (f *FrontEnd) inboundState() *inbound {
	f.inboundOnce.Do(func() {
		f.in = &inbound{unwritten: map[surface.MessageRef]int64{}, convs: map[surface.Conversation]*sync.Mutex{}, behind: map[surface.Conversation]bool{},
			gone: map[surface.Conversation]bool{}, pending: make(chan struct{}, 1)}
	})
	return f.in
}

func (s *inbound) lock(c surface.Conversation) func() {
	s.mu.Lock()
	m := s.convs[c]
	if m == nil {
		m = &sync.Mutex{}
		s.convs[c] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (s *inbound) setBehind(c surface.Conversation, b bool) {
	s.mu.Lock()
	if b {
		s.behind[c] = true
	} else {
		delete(s.behind, c)
	}
	s.mu.Unlock()
	if b {
		select {
		case s.pending <- struct{}{}:
		default:
		}
	}
}

func (s *inbound) started() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.since == 0 {
		s.since = time.Now().UnixMilli()
	}
	return s.since
}

// setGone marks c as gone and no longer behind. It reports whether c was
// not marked gone before.
func (s *inbound) setGone(c surface.Conversation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.behind, c)
	if s.gone[c] {
		return false
	}
	s.gone[c] = true
	return true
}

func (s *inbound) isGone(c surface.Conversation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gone[c]
}

func (s *inbound) isBehind(c surface.Conversation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.behind[c]
}

// receive handles a live message and moves its conversation's cursor.
// While the conversation is behind (catching up, or an earlier message
// failed), the message is left to catch-up, which takes it in its order.
func (f *FrontEnd) receive(in surface.Inbound) {
	s := f.inboundState()
	conv := in.Ref.Conv
	defer s.lock(conv)()
	// Preserve live provenance before any lookup can fail or shutdown can
	// cancel it, including calls queued behind an earlier failed call.
	if err := f.recordLiveCall(f.context(), in); err != nil {
		f.Log.Error("chat: recording a live call for retry", "err", err)
		s.setBehind(conv, true)
		return
	}
	s.mu.Lock()
	unsure := s.unsure && conv.Thread != ""
	s.mu.Unlock()
	if unsure || s.isBehind(conv) {
		s.setBehind(conv, true) // and catch up soon
		return
	}
	before := false
	if conv.Thread != "" {
		since, err := f.linkSince(f.context(), conv)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.setBehind(conv, true)
			return
		}
		before = err == nil && since > 0 && in.Time.UnixMilli() < since
	}
	// A service event queued behind a trigger or an attach can predate the
	// link even though the thread is linked by the time it is delivered.
	// Unlinked live calls still reach handle and can start conversations.
	if !before {
		if err := f.handlePrivacyRetry(f.context(), in); err != nil {
			s.setBehind(conv, true)
			return
		}
	} else if err := f.clearPrivacyRetry(f.context(), in.Ref); err != nil {
		s.setBehind(conv, true)
		return
	}
	if in.Cursor != "" {
		f.setCursor(f.context(), conv, in.Cursor)
	}
}

// Connected records that the driver is connected, catches up on every
// enabled channel and open thread, and records the names of the scopes'
// channels and the chat's layout. The driver calls it after it connects
// and after each reconnect. Until a conversation is caught up, its live
// messages wait for the catch-up.
func (f *FrontEnd) Connected() {
	f.connected()
	f.catchUpAll()
}

// catchUpAll is Connected's catch-up. When the open threads cannot be
// listed, it tries again later by itself, which is no new connection.
func (f *FrontEnd) catchUpAll() {
	ctx := f.context()
	s := f.inboundState()
	s.mu.Lock()
	if s.since == 0 {
		s.since = time.Now().UnixMilli()
	}
	s.mu.Unlock()
	f.bg.Add(1)
	go func() {
		defer f.bg.Done()
		f.nameScopes(ctx)
	}()
	f.LayoutChanged()
	convs, err := f.toCatchUp(ctx)
	// Marked behind, and sure of the threads, at once: no live message
	// gets in between.
	s.mu.Lock()
	for _, c := range convs {
		s.behind[c] = true
	}
	s.unsure = err != nil
	s.mu.Unlock()
	if err != nil {
		// Which threads are open is not known: all of it again, later.
		retry := f.Outbox.Retry
		if retry <= 0 {
			retry = 5 * time.Second
		}
		f.bg.Add(1)
		go func() {
			defer f.bg.Done()
			select {
			case <-ctx.Done():
			case <-time.After(retry):
				if ctx.Err() == nil {
					f.catchUpAll()
				}
			}
		}()
	}
	f.bg.Add(1)
	go func() {
		defer f.bg.Done()
		for _, c := range convs {
			if ctx.Err() != nil {
				return
			}
			f.catchUp(ctx, c)
		}
	}()
}

// toCatchUp returns enabled channels, open threads, and age-closed threads. A channel
// never read before is read from the front end's start: what was posted in
// it before is not an order for this front end.
func (f *FrontEnd) toCatchUp(ctx context.Context) ([]surface.Conversation, error) {
	var convs []surface.Conversation
	for ch, sc := range f.Scopes {
		if sc.Enabled {
			convs = append(convs, surface.Conversation{Channel: ch})
			if _, err := f.Outbox.Store.DB.ExecContext(ctx, `INSERT INTO chat_inbound (client, channel, thread, cursor, since)
				VALUES (?, ?, '', '', ?) ON CONFLICT DO NOTHING`, f.Name, ch, f.inboundState().started()); err != nil {
				f.Log.Error("chat: catch-up: a new channel", "channel", ch, "err", err)
			}
		}
	}
	// Failed live calls can belong to threads with no link yet. They must
	// be rediscovered after restart without replaying other old mentions.
	rows, err := f.Outbox.Store.DB.QueryContext(ctx, `SELECT DISTINCT channel, thread FROM chat_call_retries WHERE client=?`, f.Name)
	if err != nil {
		return convs, err
	}
	for rows.Next() {
		var c surface.Conversation
		if err := rows.Scan(&c.Channel, &c.Thread); err != nil {
			rows.Close()
			return convs, err
		}
		if sc, ok := f.Scopes[c.Channel]; ok && sc.Enabled && sc.Conversations {
			convs = append(convs, c)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return convs, err
	}
	api := f.API(control.Caller{Principal: f.ownerPrincipal(), Scopes: f.scopeList(), May: control.OpRead})
	threads, err := api.Threads(ctx, control.Filter{})
	if err != nil {
		f.Log.Error("chat: catch-up: listing threads", "err", err)
		return convs, err
	}
	for _, t := range threads {
		switch t.State {
		case control.Closed:
			var automatic bool
			if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT closed_by_age FROM threads WHERE id = ?`, int64(t.ID)).Scan(&automatic); err != nil {
				return convs, err
			}
			if automatic {
				convs = append(convs, f.linkConvs(t)...)
			}
		case control.Removed, control.Failed:
		default:
			// Each linked conversation, from its own cursor.
			convs = append(convs, f.linkConvs(t)...)
		}
	}
	return convs, nil
}

// catchUp handles the messages of conv after its cursor, in order, and
// stops at the first that cannot be handled. A conversation the driver
// says is gone is not asked for again.
func (f *FrontEnd) catchUp(ctx context.Context, conv surface.Conversation) {
	s := f.inboundState()
	defer s.lock(conv)()
	if s.isGone(conv) {
		s.setGone(conv)
		return
	}
	if err := f.flushLiveCalls(ctx, conv); err != nil {
		s.setBehind(conv, true)
		return
	}
	cursor, since, ok, err := f.cursor(ctx, conv)
	if err != nil {
		f.Log.Error("chat: catch-up: reading the cursor", "channel", conv.Channel, "thread", conv.Thread, "err", err)
		s.setBehind(conv, true)
		return
	}
	if !ok && conv.Thread == "" {
		// A channel never read: what was posted in it before the front
		// end started is not an order for it. From then on it is.
		if _, err := f.Outbox.Store.DB.ExecContext(ctx, `INSERT INTO chat_inbound (client, channel, thread, cursor, since)
			VALUES (?, ?, '', '', ?) ON CONFLICT DO NOTHING`, f.Name, conv.Channel, s.started()); err != nil {
			s.setBehind(conv, true)
			return
		}
		cursor, since = "", s.started()
	}
	msgs, err := f.Driver.Since(ctx, conv, cursor)
	if errors.Is(err, surface.ErrGone) {
		if _, clearErr := f.Outbox.Store.DB.ExecContext(ctx, `DELETE FROM chat_call_retries WHERE client=? AND channel=? AND thread=?`, f.Name, conv.Channel, conv.Thread); clearErr != nil {
			s.setBehind(conv, true)
			return
		}
		if s.setGone(conv) {
			f.Log.Warn("chat: catch-up: the conversation is gone; it is not caught up again", "channel", conv.Channel, "thread", conv.Thread, "err", err)
		}
		return
	}
	if err != nil {
		f.Log.Warn("chat: catch-up: the driver gave no messages", "channel", conv.Channel, "thread", conv.Thread, "err", err)
		s.setBehind(conv, true)
		return
	}
	var skippedAt int64
	skipped := "" // the cursor of the last message passed over, until a later one is stored
	for _, in := range msgs {
		if in.Direct || (cursor == "" && since > 0 && in.Time.UnixMilli() < since) {
			continue
		}
		before, err := f.handleCaughtUp(ctx, in)
		if err != nil {
			s.setBehind(conv, true)
			return
		}
		if before {
			skipped = in.Cursor
			skippedAt = in.Time.UnixMilli()
			continue
		}
		skipped = ""
		if in.Cursor != "" {
			if err := f.setCaughtUpCursor(ctx, conv, in.Cursor, in.Time.UnixMilli()); err != nil {
				s.setBehind(conv, true)
				return
			}
		}
	}
	if skipped != "" {
		if err := f.setCaughtUpCursor(ctx, conv, skipped, skippedAt); err != nil {
			s.setBehind(conv, true)
			return
		}
	}
	var pending int
	if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_call_retries WHERE client=? AND channel=? AND thread=?`, f.Name, conv.Channel, conv.Thread).Scan(&pending); err != nil {
		s.setBehind(conv, true)
		return
	}
	s.setBehind(conv, pending != 0)
}

// handleCaughtUp handles a message of a catch-up. before reports that it
// was passed over: it was written in its chat thread before that was
// linked to a hataori thread, when it was not for hataori (design, section
// 5.2). The link is looked up at each message, not once for the catch-up,
// and a message met with no link is given to no thread: a link made while
// the catch-up runs does not turn the messages already fetched into input.
func (f *FrontEnd) handleCaughtUp(ctx context.Context, in surface.Inbound) (before bool, err error) {
	conv := in.Ref.Conv
	if conv.Thread == "" {
		return false, f.handle(in)
	}
	since, err := f.linkSince(ctx, conv)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if in.Service {
			return false, nil
		}
		var pending int
		if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_call_retries WHERE client=? AND channel=? AND thread=? AND message=?`,
			f.Name, conv.Channel, conv.Thread, in.Ref.ID).Scan(&pending); err != nil {
			return false, err
		}
		if pending != 0 {
			return false, f.handlePrivacyRetry(ctx, in)
		}
		_, err := f.textCommandOnce(ctx, in)
		return false, err
	case err != nil:
		return false, err
	case in.Time.UnixMilli() < since:
		return true, f.clearPrivacyRetry(ctx, in.Ref)
	}
	return false, f.handlePrivacyRetry(ctx, in)
}

// linkSince is the same input boundary for live delivery and catch-up.
func (f *FrontEnd) linkSince(ctx context.Context, conv surface.Conversation) (int64, error) {
	var since int64
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT since FROM links WHERE client = ? AND channel = ? AND thread = ?`,
		f.Name, conv.Channel, conv.Thread).Scan(&since)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		f.Log.Error("chat: reading the link's input boundary", "channel", conv.Channel, "thread", conv.Thread, "err", err)
	}
	return since, err
}

// runCatchUp catches up again, every retry, on conversations where a
// message could not be handled, until ctx ends.
func (f *FrontEnd) runCatchUp(ctx context.Context) {
	s := f.inboundState()
	retry := f.Outbox.Retry
	if retry <= 0 {
		retry = 5 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.pending:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		s.mu.Lock()
		var convs []surface.Conversation
		for c := range s.behind {
			convs = append(convs, c)
		}
		s.mu.Unlock()
		for _, c := range convs {
			f.catchUp(ctx, c)
		}
	}
}

// cursor returns conv's cursor, and for a channel without one yet the
// time from which its messages are caught up on.
func (f *FrontEnd) cursor(ctx context.Context, conv surface.Conversation) (string, int64, bool, error) {
	var c string
	var since int64
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT cursor, since FROM chat_inbound WHERE client = ? AND channel = ? AND thread = ?`,
		f.Name, conv.Channel, conv.Thread).Scan(&c, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return c, since, err == nil, err
}

func (f *FrontEnd) setCursor(ctx context.Context, conv surface.Conversation, cursor string) error {
	_, err := f.Outbox.Store.DB.ExecContext(ctx, `INSERT INTO chat_inbound (client, channel, thread, cursor) VALUES (?, ?, ?, ?)
		ON CONFLICT (client, channel, thread) DO UPDATE SET cursor = excluded.cursor`, f.Name, conv.Channel, conv.Thread, cursor)
	if err != nil {
		f.Log.Error("chat: storing a cursor", "channel", conv.Channel, "thread", conv.Thread, "err", err)
	}
	return err
}

// Cursor progress and retirement of older, unseen live refs commit together.
// Equal timestamps remain pending: an empty history is not proof of deletion.
func (f *FrontEnd) setCaughtUpCursor(ctx context.Context, conv surface.Conversation, cursor string, at int64) error {
	return f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_call_retries WHERE client=? AND channel=? AND thread=? AND at<?`, f.Name, conv.Channel, conv.Thread, at); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_inbound(client,channel,thread,cursor) VALUES(?,?,?,?) ON CONFLICT(client,channel,thread) DO UPDATE SET cursor=excluded.cursor`, f.Name, conv.Channel, conv.Thread, cursor)
		return err
	})
}
