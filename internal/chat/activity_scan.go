package chat

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
)

// scanActivityTurn reuses the start position already retained by track (or
// restored by catchUp on restart). Unlike reader.scan, it never subscribes
// from zero to reconstruct an attachment. Missing state fails closed.
// The existing authorized API still applies scope and text-read filtering.
func scanActivityTurn(ctx context.Context, r *reader, end control.Event, fn func(control.Event)) error {
	q := r.quiet[end.Thread]
	if q == nil || q.turn == 0 || q.turn >= end.Pos {
		return nil
	}
	start := q.turn
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	evs, err := r.api.Events(ctx, control.Filter{Thread: end.Thread}, start-1)
	if err != nil {
		return err
	}
	defer stopEvents(cancel, evs)
	first := true
	for e := range evs {
		if e.Kind == control.CaughtUp || e.Pos >= end.Pos {
			return nil
		}
		if e.Thread != end.Thread {
			return fmt.Errorf("activity: unexpected thread")
		}
		if first {
			if e.Pos != start || e.Kind != "turn_started" {
				return fmt.Errorf("activity: missing turn start")
			}
			first = false
		} else if e.Kind == "turn_started" || e.Kind == "turn_ended" {
			return fmt.Errorf("activity: unexpected turn boundary")
		}
		fn(e)
	}
	return ctx.Err()
}
