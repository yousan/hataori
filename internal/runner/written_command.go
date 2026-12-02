package runner

import (
	"context"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

// markWrittenActions commits correlation and the written marker together,
// before contacting the holder. A crash must never expose a new written
// marker with a previous attempt's command identity.
func (r *Runner) markWrittenActions(lv *live, a agent.Actions) error {
	return r.Store.Update(context.Background(), func(tx *store.Tx) error {
		return r.setWrittenTx(context.Background(), tx, lv, a.Inputs, true, a.InputText, a.InputCommands)
	})
}
