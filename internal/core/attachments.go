package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

var errInputCopies = errors.New("the required file copies could not be verified or stored")

func refusedInputCopies() error { return fmt.Errorf("%w: %w", errInputCopies, session.ErrRefused) }

// inputStorageFull refuses an input whose required copies do not fit in the
// target session's attachment storage. Its text is the store's, which names
// the limit; it is still a refusal of the input's copies.
type inputStorageFull struct{ limit string }

func (e inputStorageFull) Error() string   { return e.limit + ": " + session.ErrRefused.Error() }
func (e inputStorageFull) Unwrap() []error { return []error{errInputCopies, session.ErrRefused} }

// refusedCopies is the refusal for an error of the attachment store.
func refusedCopies(err error) error {
	var limit interface{ StorageLimit() bool }
	if errors.As(err, &limit) && limit.StorageLimit() {
		return inputStorageFull{err.Error()}
	}
	return refusedInputCopies()
}

// CopyReferenced reports whether an input the core holds and has not
// delivered yet names the prepared copy ledger key: an open or approved
// proposal, a held action of an away machine, or a session's first input.
// The key's text is matched in what is stored, so nothing that could still
// resolve the copy is missed. Attachments reclaim a copy only when false.
func (c *Core) CopyReferenced(ctx context.Context, key string) (bool, error) {
	var found bool
	err := c.Store.DB.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM proposals WHERE state IN ('open','approved') AND instr(call,?1)>0) OR
		EXISTS(SELECT 1 FROM machine_held_actions WHERE state IN ('pending','dispatching') AND instr(data,?1)>0) OR
		EXISTS(SELECT 1 FROM sessions WHERE instr(first_input,?1)>0)`, key).Scan(&found)
	return found, err
}

func (c *Core) newAttachmentSession(ctx context.Context, tx *store.Tx, sid int64) (int64, error) {
	if check, ok := c.Attachments.(interface {
		FreshSessionID(context.Context, int64) (int64, error)
	}); ok {
		next, err := check.FreshSessionID(ctx, sid)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, refusedInputCopies()
		}
		if next < sid {
			return 0, refusedInputCopies()
		}
		if next != sid {
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET id=? WHERE id=?`, next, sid); err != nil {
				return 0, err
			}
		}
		return next, nil
	}
	return sid, nil
}

func inputCopies(files []control.IncomingFile) bool {
	for _, f := range files {
		if f.Copy != nil {
			return true
		}
	}
	return false
}

func (c *Core) prepareStartCopies(ctx context.Context, tx *store.Tx, sid int64, key string, in control.Input) (control.Input, func(bool), error) {
	resolver, ok := c.Attachments.(interface {
		ResolveTx(context.Context, *store.Tx, int64, string, []control.IncomingFile) ([]control.InputFile, func(bool), error)
	})
	if !ok {
		return in, nil, refusedInputCopies()
	}
	files, done, err := resolver.ResolveTx(ctx, tx, sid, key, in.Attachments)
	if err != nil {
		if ctx.Err() != nil {
			return in, done, ctx.Err()
		}
		return in, done, refusedCopies(err)
	}
	in.Files, in.Attachments = files, nil
	return in, done, nil
}

// resolveAttachments resolves the files of an input. With done set, for an
// input to a running session, a store that can sets *done to a release the
// caller calls once with whether the input was taken; for one that was not,
// the store removes the copies it added.
func (c *Core) resolveAttachments(ctx context.Context, sid int64, from, key string, in control.Input, done *func(bool)) (control.Input, error) {
	if len(in.Attachments) == 0 {
		return in, nil
	}
	var confined bool
	var machine string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT t.confined,coalesce(t.machine,'') FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE s.id=?`, sid).Scan(&confined, &machine); err != nil {
		return in, err
	}
	var reason, code string
	if confined {
		reason, code = "attachments for confined sessions are not enabled", control.SkipConfined
	} else if machine != store.LocalMachine {
		// The copy lives on the daemon's machine. Never give a remote agent
		// that path without a separately verified worker transfer.
		reason, code = "attachments for remote workers are not enabled", control.SkipRemote
	}
	if reason != "" {
		for _, f := range in.Attachments {
			if f.Copy != nil {
				return in, fmt.Errorf("%s; nothing was sent", reason)
			}
		}
		for _, f := range in.Attachments {
			in.Files = append(in.Files, control.InputFile{Name: f.Name, Reason: reason, ReasonCode: code})
		}
		in.Attachments = nil
		return in, nil
	}
	client, _, _ := people.Split(from)
	var files []control.InputFile
	var err error
	sender, ok := c.Attachments.(interface {
		ResolveSend(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, func(bool), error)
	})
	switch {
	case done != nil && ok:
		var release func(bool)
		files, release, err = sender.ResolveSend(ctx, sid, client, key, in.Attachments)
		if err == nil && release != nil {
			*done = release
		}
	case c.Attachments != nil:
		files, err = c.Attachments.Resolve(ctx, sid, client, key, in.Attachments)
	default:
		for _, f := range in.Attachments {
			if f.Copy != nil {
				return in, fmt.Errorf("attachment storage is unavailable; nothing was sent")
			}
			files = append(files, control.InputFile{Name: f.Name, Reason: "attachment storage is unavailable", ReasonCode: control.SkipStorageUnavailable})
		}
	}
	if err != nil {
		if inputCopies(in.Attachments) {
			if ctx.Err() != nil {
				return in, ctx.Err()
			}
			return in, refusedCopies(err)
		}
		return in, err
	}
	in.Files, in.Attachments = files, nil
	return in, nil
}
