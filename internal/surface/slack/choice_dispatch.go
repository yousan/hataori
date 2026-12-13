package slack

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// choicePress is one normalized single-choice press. The caller owns service
// decoding, envelope replay suppression and ACK before calling dispatchChoice.
type choicePress struct {
	Author surface.Author
	Ref    surface.MessageRef
	Token  string
}

// dispatchChoice calls choose synchronously once for a complete, admitted press.
// The final context check is admission: later cancellation cannot undo a call.
// Repeated presses are independent, even with the same author, target and token.
// This boundary neither authorizes an answer nor reports delivery success, and
// never retries the callback. A sink's Choice method can be passed as choose.
func dispatchChoice(ctx context.Context, press choicePress, choose func(surface.Selection)) {
	if choose == nil || press.Author.ID == "" || press.Ref.Conv.Channel == "" || press.Ref.ID == "" || press.Token == "" {
		return
	}
	if press.Author.Kind < surface.Person || press.Author.Kind > surface.Webhook {
		return
	}
	if ctx.Err() != nil {
		return
	}
	choose(surface.Selection{
		Author: press.Author,
		Ref:    press.Ref,
		Token:  press.Token,
		Tokens: []string{press.Token},
	})
}
