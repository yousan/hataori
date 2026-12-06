package runner

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/store"
)

// hasOpenQuestionTx checks all open requests, including approvals, for exactly
// one session in the transaction that would close or sleep it. A database error
// is not proof of absence. Preparation for #1111: Shut/endAside are not wired
// to this helper yet; their existing callsites remain separately coordinated.
func hasOpenQuestionTx(ctx context.Context, tx *store.Tx, sid int64) (bool, error) {
	var open bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE session_id = ? AND state = 'open')`, sid).Scan(&open)
	if err != nil {
		return false, fmt.Errorf("runner: session %d open requests: %w", sid, err)
	}
	return open, nil
}
