package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

// Link shows thread id in one more conversation (design, section 5.2).
func (a *api) Link(ctx context.Context, id control.ThreadID, l control.LinkRef) (control.LinkRef, error) {
	if l.Client == "" || l.Channel == "" {
		// A caller not granted Link is refused that first, as always.
		if _, err := a.threadScope(ctx, "Link", id); errors.Is(err, ErrForbidden) {
			return control.LinkRef{}, err
		}
		return control.LinkRef{}, fmt.Errorf("core: link thread %d: a link names a client and a channel", id)
	}
	scope, err := a.threadScope(ctx, "Link", id)
	if err != nil {
		return control.LinkRef{}, err
	}
	// The channel first, so that every link refused for its channel is
	// logged with the thread, the client and the channel; then the caller,
	// as for Send.
	sc := a.c.Scopes[scope]
	own := l.Client == sc.Owner && l.Channel == scope
	if !own && !slices.Contains(sc.ShowIn, l.Client+":"+l.Channel) {
		a.c.Log.Warn("link refused", "thread", int64(id), "client", l.Client, "channel", l.Channel,
			"scope", scope, "reason", "the channel is neither the scope's own nor in its show_in")
		return control.LinkRef{}, fmt.Errorf("core: link thread %d in %s:%s: not in the show_in of scope %q: %w",
			id, l.Client, l.Channel, scope, ErrForbidden)
	}
	if err := a.act(ctx, control.OpSend, "Link", scope); err != nil {
		return control.LinkRef{}, err
	}
	if err := a.subscriptionThread(ctx, "Link", scope, id); err != nil {
		return control.LinkRef{}, err
	}
	hidden, err := a.privateFromSession(ctx, id)
	if err != nil {
		return control.LinkRef{}, err
	}
	if hidden {
		return control.LinkRef{}, a.refused("Link", scope, "another session's private conversation")
	}
	// One link at a time per channel: two attaches of one thread there
	// open one conversation.
	defer a.c.locks.lock("link:" + l.Client + "\x00" + l.Channel)()
	db := a.c.Store.DB
	// A conversation that was there before: what was written in it until
	// now was written with no link, and is no input (since). Its client did
	// not open it for this link (opened).
	there := l.Thread != ""
	clientOpened := false
	if there {
		var other int64
		err := db.QueryRowContext(ctx, `SELECT thread_id FROM links WHERE client = ? AND channel = ? AND thread = ?`,
			l.Client, l.Channel, l.Thread).Scan(&other)
		switch {
		case err == nil && control.ThreadID(other) == id:
			return l, nil // linked already: nothing changes
		case err == nil:
			a.c.Log.Warn("link refused", "thread", int64(id), "client", l.Client, "channel", l.Channel,
				"reason", fmt.Sprintf("the conversation shows thread %d", other))
			return control.LinkRef{}, fmt.Errorf("core: link thread %d in %s:%s:%s: %w", id, l.Client, l.Channel, l.Thread,
				control.ErrLinkedElsewhere)
		case !errors.Is(err, sql.ErrNoRows):
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: %w", id, err)
		}
		kind, err := a.c.Kind(ctx, id)
		if err != nil {
			return control.LinkRef{}, err
		}
		if kind.Confined() {
			if err := a.c.checkConfinedLink(ctx, l, kind, scope); err != nil {
				return control.LinkRef{}, err
			}
		}
	} else {
		// A conversation of the thread in that channel already: it is shown
		// there, and nothing is opened.
		var have control.LinkRef
		err := db.QueryRowContext(ctx, `SELECT client, channel, thread FROM links WHERE thread_id = ? AND client = ? AND channel = ?
			ORDER BY id LIMIT 1`, int64(id), l.Client, l.Channel).Scan(&have.Client, &have.Channel, &have.Thread)
		if err == nil {
			return have, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: %w", id, err)
		}
		owner, ok := a.c.Owners[l.Client]
		if !ok {
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: no client %q opens conversations", id, l.Client)
		}
		var title string
		if err := db.QueryRowContext(ctx, `SELECT title FROM threads WHERE id = ?`, int64(id)).Scan(&title); err != nil {
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: %w", id, err)
		}
		if title == "" {
			title = fmt.Sprintf("#%d", id)
		}
		opened, made, err := owner.NewThread(ctx, l.Channel, "", title)
		if err != nil {
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: %s: %w", id, l.Client, err)
		}
		if opened.Client != l.Client || opened.Channel != l.Channel || opened.Thread == "" {
			return control.LinkRef{}, fmt.Errorf("core: link thread %d: %s opened a conversation elsewhere: %s %s %s",
				id, l.Client, opened.Client, opened.Channel, opened.Thread)
		}
		l, clientOpened = opened, made
		if !clientOpened {
			kind, err := a.c.Kind(ctx, id)
			if err != nil {
				return control.LinkRef{}, err
			}
			if kind.Confined() {
				if err := a.c.checkConfinedLink(ctx, l, kind, scope); err != nil {
					return control.LinkRef{}, err
				}
			}
		}
	}
	now := time.Now().UnixMilli()
	since := now
	if clientOpened {
		since = 0
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO links (thread_id, client, channel, thread, made_by, created_at, since, opened) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		int64(id), l.Client, l.Channel, l.Thread, string(a.caller.Principal), now, since, clientOpened); err != nil {
		return control.LinkRef{}, fmt.Errorf("core: link thread %d: %w", id, err)
	}
	a.c.Log.Info("thread linked", "thread", int64(id), "client", l.Client, "channel", l.Channel, "conversation", l.Thread,
		"person", string(a.caller.Principal))
	return l, nil
}

// ownLink returns l when it is one of thread id's links and of the client
// the input came from (from, "<client>:<id>"), and nil otherwise: an input
// or answer names only a link it can have come through. A caller with no
// From, such as the supervisor or the control socket, came through none.
func (c *Core) ownLink(ctx context.Context, q querier, id control.ThreadID, l *control.LinkRef, from string) (*control.LinkRef, error) {
	if l == nil {
		return nil, nil
	}
	if client, _, ok := people.Split(from); !ok || client != l.Client {
		return nil, nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM links WHERE thread_id = ? AND client = ? AND channel = ? AND thread = ?`,
		int64(id), l.Client, l.Channel, l.Thread).Scan(&n); err != nil {
		return nil, fmt.Errorf("core: link of thread %d: %w", id, err)
	}
	if n == 0 {
		return nil, nil
	}
	return l, nil
}

// checkConfinedLink asks the receiving client before accepting a confined
// thread's link. An absent checker or an uncertain answer fails closed.
func (c *Core) checkConfinedLink(ctx context.Context, l control.LinkRef, kind control.ThreadKind, scope string) error {
	checker, ok := c.Owners[l.Client].(control.LinkChecker)
	if !ok {
		c.Log.Warn("link refused", "client", l.Client, "channel", l.Channel, "reason", "the client cannot check thread privacy")
		return fmt.Errorf("core: the client cannot check thread privacy: %w", control.ErrForbidden)
	}
	var err error
	if scoped, ok := c.Owners[l.Client].(control.ScopedLinkChecker); ok {
		err = scoped.CheckScopedLink(ctx, l, kind, scope)
	} else {
		err = checker.CheckLink(ctx, l, kind)
	}
	if err != nil {
		c.Log.Warn("link refused", "client", l.Client, "channel", l.Channel, "reason", "the client did not allow a confined link")
	}
	return err
}
