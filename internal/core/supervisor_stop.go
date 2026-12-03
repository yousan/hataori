package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// limitHeldTx keeps in, a message to thread id of scope, for the
// supervisor's next wake instead of giving it to the agent, when id is one
// of the supervisor's threads and the scope's supervisor waker stopped it
// for its agent's usage limit (supervisor_stops): the agent could only fail
// the turn again. It reports whether it kept it. The waker's notice of the
// stop says why; the first wake after it carries the message.
func (c *Core) limitHeldTx(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID, who control.Principal, in control.Input) (bool, error) {
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM threads WHERE id = ?`, int64(id)).Scan(&kind); err != nil {
		return false, fmt.Errorf("core: send to %v: %w", id, err)
	}
	if control.ThreadKind(kind) != control.KindSupervisor {
		return false, nil
	}
	var active int
	err := tx.QueryRowContext(ctx, `SELECT active FROM supervisor_stops WHERE scope = ?`, scope).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || err == nil && active == 0 {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("core: send to %v: the supervisor's stop: %w", id, err)
	}
	text := in.Text
	if n := len(in.Attachments); n > 0 {
		text += fmt.Sprintf("\n(%d attached files were not kept: send them again once you can work.)", n)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO supervisor_held (scope, thread, principal, text, at) VALUES (?, ?, ?, ?, ?)`,
		scope, int64(id), string(who), text, c.now().UnixMilli())
	if err != nil {
		return false, fmt.Errorf("core: send to %v: keeping it for the supervisor's next wake: %w", id, err)
	}
	return true, nil
}
