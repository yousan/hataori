package runner

import (
	"context"
	"errors"
	"strconv"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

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
			var denied error
			err := r.Store.Update(context.Background(), func(tx *store.Tx) error {
				denied = r.RevalidateInitial(context.Background(), tx, lv.id)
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
			if err := r.revalidatePending(lv, pending, false); err != nil {
				return err
			}
		}
	}
	return nil
}
