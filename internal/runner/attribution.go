package runner

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

const attributionPrefix = "@turn-attribution/v1:"

// Negative offsets distinguish private journal metadata from every external
// source path, including a file whose name happens to use our prefix.
func attributionRead(a agent.TurnAttribution) readRange {
	b, _ := json.Marshal(a)
	return readRange{path: attributionPrefix + base64.RawURLEncoding.EncodeToString(b), start: -1, end: -1}
}

func readAttribution(rd readRange) (*agent.TurnAttribution, error) {
	if rd.start >= 0 && rd.end >= 0 {
		return nil, nil
	}
	if rd.start != -1 || rd.end != -1 || !strings.HasPrefix(rd.path, attributionPrefix) {
		return nil, errors.New("runner: invalid attribution journal entry")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(rd.path, attributionPrefix))
	if err != nil {
		return nil, err
	}
	var a agent.TurnAttribution
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	if a.Current < 0 {
		return nil, errors.New("runner: invalid attribution turn")
	}
	for key, turn := range a.Turns {
		if key == "" || turn <= 0 {
			return nil, errors.New("runner: invalid native attribution")
		}
	}
	return &a, nil
}

func openAttributionTurn(ctx context.Context, tx *store.Tx, id int64) (int64, error) {
	var turn int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM turns WHERE session_id=? AND ended_at IS NULL`, id).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return turn, err
}

// prepareAttribution runs before the first decode, even when a new Send has
// committed but its input has not been handed over. Input ownership is not
// inferred from text, a pending paste, or the codec's native running flag.
func (r *Runner) prepareAttribution(lv *live, b *batch) error {
	c, ok := lv.codec.(agent.TurnAttributor)
	if !ok || r.Store == nil || b.attributionBefore != nil {
		return nil
	}
	a := c.TurnAttribution()
	wasWaiting := a.Waiting
	// No provisional start may survive a batch boundary. Old journals lack
	// a durable binding; unknown replayed prompts must fail closed.
	for key, bound := range a.Turns {
		if bound == 0 {
			delete(a.Turns, key)
		}
	}
	var turn int64
	if err := r.Store.DB.QueryRow(`SELECT coalesce((SELECT id FROM turns WHERE session_id=? AND ended_at IS NULL),0),state='waiting' FROM sessions WHERE id=?`, lv.id, lv.id).Scan(&turn, &a.Waiting); err != nil {
		return err
	}
	if turn != 0 && turn != a.Current && a.Native != "" && (wasWaiting || a.Turns[a.Native] != 0) {
		// A durable Answer explicitly continues the waiting native prompt.
		// Ordinary Send, including an input that joins, never rebinds it.
		continuation, err := attributionAnswer(context.Background(), r.Store.DB, lv.id, turn)
		if err != nil {
			return err
		}
		if continuation {
			a.Turns[a.Native] = turn
		}
	}
	a.Current = turn
	c.RestoreTurnAttribution(a)
	b.attributionBefore = &a
	return nil
}

type attributionQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func attributionAnswer(ctx context.Context, q attributionQuery, id, turn int64) (bool, error) {
	var answer bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE kind='answer' AND json_extract(data,'$.session')=? AND json_extract(data,'$.turn')=?)`, id, turn).Scan(&answer)
	return answer, err
}

// A core Answer can commit before an event-only batch or after a read.
// Preserve its continuation before Current advances, using either the read's
// context or the codec's still-waiting metadata. Delivery remains independent.
func commitAttributionAnswer(ctx context.Context, tx *store.Tx, id int64, before *agent.TurnAttribution, a *agent.TurnAttribution) error {
	if before == nil {
		before = a
	}
	if !before.Waiting || before.Native == "" {
		return nil
	}
	turn, err := openAttributionTurn(ctx, tx, id)
	if err != nil || turn == 0 {
		return err
	}
	answer, err := attributionAnswer(ctx, tx, id, turn)
	if err != nil {
		return err
	}
	if answer {
		if a.Turns == nil {
			a.Turns = map[string]int64{}
		}
		a.Turns[before.Native] = turn
	}
	return nil
}

func bindAttribution(a *agent.TurnAttribution, native string, turn int64) {
	if native == "" || turn == 0 {
		return
	}
	if a.Turns == nil {
		a.Turns = map[string]int64{}
	}
	a.Native, a.Turns[native] = native, turn
}

func compactAttribution(a agent.TurnAttribution) agent.TurnAttribution {
	// Unknown old keys fail closed; only the active segment needs a binding.
	if turn, ok := a.Turns[a.Native]; ok && turn > 0 {
		a.Turns = map[string]int64{a.Native: turn}
	} else {
		a.Turns = nil
	}
	return a
}
