package runner

import (
	"context"
	"errors"
	"strconv"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/store"
)

func (r *Runner) prepareInitial(sid int64) context.Context {
	ctx := context.Background()
	if r.PrepareInitial != nil {
		ctx = r.PrepareInitial(ctx, sid)
	}
	return ctx
}

// A codec can retain input across many polls. Recheck its durable caller when
// the codec finally produces a transport write, as well as at initial handoff.
func (r *Runner) revalidateActions(lv *live, a agent.Actions) error {
	if len(a.Keys) == 0 && len(a.Write) == 0 && len(a.Reply) == 0 {
		return nil
	}
	for _, id := range a.Inputs {
		if id == firstInputID {
			if r.RevalidateInitial == nil {
				continue
			}
			ctx := r.prepareInitial(lv.id)
			var denied error
			err := r.Store.Update(ctx, func(tx *store.Tx) error {
				// A codec may retry a refused paste. An empty durable slot is a
				// withdrawn/reported input, never fresh authorization to write.
				var raw string
				if err := tx.QueryRowContext(ctx, `SELECT first_input FROM sessions WHERE id=?`, lv.id).Scan(&raw); err != nil {
					return err
				}
				if raw == "" {
					denied = core.ErrForbidden
					return nil
				}
				denied = r.RevalidateInitial(ctx, tx, lv.id)
				if errors.Is(denied, core.ErrInitialEvidenceUnavailable) {
					return denied // a joined failure must roll back, even with ErrForbidden
				}
				if errors.Is(denied, core.ErrForbidden) {
					return nil
				}
				return denied
			})
			if err != nil {
				return err
			}
			if denied != nil {
				r.Store.DB.QueryRow(`SELECT last_seq FROM sessions WHERE id=?`, lv.id).Scan(&lv.seq)
				return denied
			}
		} else if pending, err := strconv.ParseInt(id, 10, 64); err == nil {
			if r.RevalidatePending != nil {
				var exists bool
				var written int
				if err := r.Store.DB.QueryRow(`SELECT count(*)>0,coalesce(max(written),0) FROM pending_inputs WHERE id=? AND session_id=?`, pending, lv.id).Scan(&exists, &written); err != nil {
					return err
				}
				if !exists {
					return core.ErrForbidden
				}
				if written != 0 {
					continue
				}
			}
			if err := r.revalidatePending(lv, pending, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// A no-write proof outside the local rejection wrapper may describe a different
// attempt. Only the rejected local attempt itself can release retry protection.
func localPreSendRefusal(err error) bool {
	var local *localMachineActionError
	var nothing *holder.NotSent
	return errors.As(err, &local) && errors.As(local.error, &nothing)
}

// A later local refusal in a multi-effect action cannot prove that an earlier
// effect was unsent. Limit immediate answer reconsideration to one hook reply.
func localAnswerPreSendRefusal(a agent.Actions, err error) bool {
	return len(a.Reply) == 1 && len(a.Keys) == 0 && len(a.Write) == 0 && localPreSendRefusal(err)
}
