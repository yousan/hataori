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
		return in, done, refusedInputCopies()
	}
	in.Files, in.Attachments = files, nil
	return in, done, nil
}

func (c *Core) resolveAttachments(ctx context.Context, sid int64, from, key string, in control.Input) (control.Input, error) {
	if len(in.Attachments) == 0 {
		return in, nil
	}
	var confined bool
	var machine string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT t.confined,coalesce(t.machine,'') FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE s.id=?`, sid).Scan(&confined, &machine); err != nil {
		return in, err
	}
	var reason string
	if confined {
		reason = "attachments for confined sessions are not enabled"
	} else if machine != store.LocalMachine {
		// The copy lives on the daemon's machine. Never give a remote agent
		// that path without a separately verified worker transfer.
		reason = "attachments for remote workers are not enabled"
	}
	if reason != "" {
		for _, f := range in.Attachments {
			if f.Copy != nil {
				return in, fmt.Errorf("%s; nothing was sent", reason)
			}
		}
		for _, f := range in.Attachments {
			in.Files = append(in.Files, control.InputFile{Name: f.Name, Reason: reason})
		}
		in.Attachments = nil
		return in, nil
	}
	client, _, _ := people.Split(from)
	var files []control.InputFile
	var err error
	if c.Attachments != nil {
		files, err = c.Attachments.Resolve(ctx, sid, client, key, in.Attachments)
	} else {
		for _, f := range in.Attachments {
			if f.Copy != nil {
				return in, fmt.Errorf("attachment storage is unavailable; nothing was sent")
			}
			files = append(files, control.InputFile{Name: f.Name, Reason: "attachment storage is unavailable"})
		}
	}
	if err != nil {
		if inputCopies(in.Attachments) {
			if ctx.Err() != nil {
				return in, ctx.Err()
			}
			return in, refusedInputCopies()
		}
		return in, err
	}
	in.Files, in.Attachments = files, nil
	return in, nil
}
