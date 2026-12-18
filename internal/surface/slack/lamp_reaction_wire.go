package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// lampReactionWire is the request one lamp write sends: the Web API method
// and its JSON body. It is not sent, paced or retried here.
type lampReactionWire struct {
	method string
	body   []byte
}

// lampReactionWireBody lists the only fields a reaction write sends, in the
// order the captured requests carry them.
type lampReactionWireBody struct {
	Channel   string `json:"channel"`
	Timestamp string `json:"timestamp"`
	Name      string `json:"name"`
}

// lampReactionResponse is what the transport read for one pending
// reactions.add or reactions.remove call. err reports a transport failure: no
// complete response was read, so status and body mean nothing.
type lampReactionResponse struct {
	status int
	body   []byte
	err    error
}

// The only service error recorded as proof of a confirmed state: a second
// reactions.add of the same reaction answered HTTP 200, ok=false and this code.
const slackAlreadyReacted = "already_reacted"

// These diagnostics are fixed strings: they never carry the reaction name,
// IDs, the body or any service text.
var (
	errLampReactionWire      = errors.New("slack: lamp reaction request needs a lamp write to one exact message and a reaction name, in valid UTF-8")
	errLampReactionUncertain = errors.New("slack: lamp reaction outcome is uncertain; observe again before another attempt")
)

// encodeLampReaction selects reactions.add for an add and reactions.remove
// for a removal, and encodes intent's exact target: channel is the
// conversation's channel and timestamp is the message's own ID. The thread is
// never sent; a reply is addressed by its own ID. name is the reaction name
// the caller mapped from intent's status, sent unchanged.
//
// A status that is not one of the four lamps, a missing channel, message ID
// or name, or invalid UTF-8 in any value produces no request. Values are
// never trimmed or repaired.
func encodeLampReaction(intent lampIntent, name string) (lampReactionWire, error) {
	if intent.Status < surface.Working || intent.Status > surface.Failed {
		return lampReactionWire{}, errLampReactionWire
	}
	ref := intent.Message
	if ref.Conv.Channel == "" || ref.ID == "" || name == "" {
		return lampReactionWire{}, errLampReactionWire
	}
	// JSON replaces malformed UTF-8; refuse it rather than change a value.
	if !utf8.ValidString(ref.Conv.Channel) || !utf8.ValidString(ref.ID) || !utf8.ValidString(name) {
		return lampReactionWire{}, errLampReactionWire
	}
	method := lampRemoveMethod
	if intent.Add {
		method = lampAddMethod
	}
	body, err := json.Marshal(lampReactionWireBody{Channel: ref.Conv.Channel, Timestamp: ref.ID, Name: name})
	if err != nil {
		return lampReactionWire{}, errLampReactionWire
	}
	return lampReactionWire{method: method, body: body}, nil
}

// classifyLampReaction turns the response to intent, the exact pending write
// it answers, into the lamp outcome applyLamps confirms. It issues nothing.
//
// Applied needs HTTP 200, ok=true and no error member. Already present is
// only the recorded answer to an add: HTTP 200, ok=false, error
// already_reacted. Everything else, including that answer to a removal, any
// other error, a transport failure, another status, or a body that is not an
// unambiguous JSON object with a boolean ok, is uncertain: the returned error
// wraps errLampReactionUncertain, and applyLamps never retries it. A
// confirmed outcome returns no error, since a success with an error is
// uncertain to callPaced.
func classifyLampReaction(intent lampIntent, resp lampReactionResponse) (lampOutcome, error) {
	uncertain := lampOutcome{intent: intent, state: lampOutcomeUncertain}
	if resp.err != nil {
		// Context errors carry no service text; keep them for the caller.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(resp.err, cause) {
				return uncertain, fmt.Errorf("slack: lamp reaction response not read: %w: %w", errLampReactionUncertain, cause)
			}
		}
		return uncertain, fmt.Errorf("slack: lamp reaction response not read: %w", errLampReactionUncertain)
	}
	if resp.status != 200 {
		return uncertain, fmt.Errorf("slack: lamp reaction answered HTTP %d: %w", resp.status, errLampReactionUncertain)
	}
	// The mutation reader rejects duplicate keys, case variants of ok and
	// error, invalid UTF-8 and anything after the object.
	fields, valid := mutationResponseObject(resp.body)
	if !valid {
		return uncertain, fmt.Errorf("slack: lamp reaction response is not an unambiguous JSON object: %w", errLampReactionUncertain)
	}
	ok, isBool := wireBool(fields["ok"])
	if !isBool {
		return uncertain, fmt.Errorf("slack: lamp reaction response has no boolean ok: %w", errLampReactionUncertain)
	}
	if ok {
		if _, hasError := fields["error"]; hasError {
			return uncertain, fmt.Errorf("slack: lamp reaction response is both ok and an error: %w", errLampReactionUncertain)
		}
		return lampOutcome{intent: intent, state: lampOutcomeApplied}, nil
	}
	if code, _ := wireString(fields["error"]); code == slackAlreadyReacted && intent.Add {
		return lampOutcome{intent: intent, state: lampOutcomeAlreadyPresent}, nil
	}
	return uncertain, fmt.Errorf("slack: lamp reaction was refused: %w", errLampReactionUncertain)
}
