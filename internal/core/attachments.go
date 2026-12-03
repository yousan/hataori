package core

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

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
		return in, err
	}
	in.Files, in.Attachments = files, nil
	return in, nil
}
