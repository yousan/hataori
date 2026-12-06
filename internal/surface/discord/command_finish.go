package discord

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/yousan/hataori/internal/surface"
)

var _ surface.CommandFinisher = (*Driver)(nil)

// FinishCommand dismisses the original response, using only the existing
// in-memory command handle. A retry never posts a follow-up or a new DM.
func (d *Driver) FinishCommand(ctx context.Context, ref surface.MessageRef) error {
	const op = "dismiss a command response"
	if !strings.HasPrefix(ref.ID, commandReplyPrefix) {
		return refusal(op, "not a command response")
	}
	id, err := snowflake.Parse(strings.TrimPrefix(ref.ID, commandReplyPrefix))
	if err != nil {
		return refusal(op, "not a command response")
	}
	d.mu.Lock()
	a := d.answers[id]
	if a != nil && time.Since(a.at) > answerWithin {
		delete(d.answers, id)
		a = nil
	}
	d.mu.Unlock()
	if a == nil {
		return nil // expired, or no in-memory handle after restart
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ref.Conv != a.conv {
		return refusal(op, "the response belongs to another conversation")
	}
	if a.finished {
		return nil
	}
	if time.Since(a.at) > answerWithin {
		a.finished = true
		a.token = ""
		return nil
	}
	// Retry only DELETE, while the original handle is still valid. A single
	// transient failure must not need another gateway delivery to settle.
	deadline := time.Now().Add(10 * time.Second)
	if expiry := a.at.Add(answerWithin); expiry.Before(deadline) {
		deadline = expiry
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		err = interactionError(op, d.client.Do(rest.DeleteInteractionResponse.Compile(nil, a.app, a.token), nil, nil, rest.WithCtx(ctx)))
		var e *Error
		if err == nil || (errors.As(err, &e) && (e.Code == codeUnknownMessage || e.Code == codeInvalidWebhookToken)) {
			a.finished = true
			a.token = ""
			return nil
		}
		if !errors.As(err, &e) || !e.Temporary() || attempt == 2 || ctx.Err() != nil {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return interactionError(op, ctx.Err())
		case <-timer.C:
		}
	}
	return err
}

// Interaction failures can carry a token in the route, transport error or
// service message. Retain only status/code for classification and logging;
// never retain the original error in an unwrap chain.
func interactionError(op string, err error) error {
	if err == nil {
		return nil
	}
	e := &Error{Op: op, Err: errors.New("interaction request failed")}
	var re *rest.Error
	if errors.As(err, &re) {
		if re.Response != nil {
			e.Status = re.Response.StatusCode
		}
		e.Code = int(re.Code)
		e.Message = "interaction request failed"
	}
	return e
}
