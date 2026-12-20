package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// accountWindowEvidence reads the local account of the failed main session,
// including windows last observed by another session of that login. A zero at
// means it cannot establish the state of the account. The caller compares the
// observation time with the limit failure when it decides which agent to wake.
func accountWindowEvidence(ctx context.Context, tx *store.Tx, account session.Login, now time.Time) (at time.Time, exhausted bool, err error) {
	var oldest, every, latest int64
	var raw []byte
	// The account projection retains omitted windows. Its oldest observation
	// and shortest cadence bound the age of every window used for a reopen.
	// For exhaustion use the time of the newest full window itself, even if
	// another window has an older observation. Legacy rows have one age.
	var fullAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT at, every, report_at, windows,
		(SELECT max(json_extract(value, '$.At')) FROM json_each(agent_limits.observations)
		 WHERE json_extract(value, '$.Window.used') = 100)
		FROM agent_limits WHERE machine=? AND agent=? AND config_dir=?`,
		store.LocalMachine, account.Agent, account.Dir).Scan(&oldest, &every, &latest, &raw, &fullAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	var windows []control.LimitWindow
	if err := json.Unmarshal(raw, &windows); err != nil {
		return time.Time{}, false, err
	}
	if len(windows) == 0 || oldest <= 0 || latest > now.UnixMilli() || oldest > now.UnixMilli() {
		return time.Time{}, false, nil
	}
	usable := every > 0 && now.UnixMilli()-oldest <= every
	for _, window := range windows {
		if strings.TrimSpace(window.Name) == "" || window.Used < 0 || window.Used > 100 {
			return time.Time{}, false, nil
		}
		if window.Used == 100 {
			exhausted = true
		}
		if window.Resets != nil && !window.Resets.After(now) {
			usable = false // the percentage describes the previous period
		}
	}
	if exhausted {
		if fullAt.Valid {
			oldest = fullAt.Int64
		}
		if oldest > 0 && oldest <= now.UnixMilli() {
			return time.UnixMilli(oldest), true, nil
		}
	} else if usable {
		return time.UnixMilli(oldest), false, nil
	}
	return time.Time{}, false, nil
}
