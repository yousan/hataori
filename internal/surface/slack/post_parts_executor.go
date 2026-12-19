package slack

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

// postPartsCallbacks supply normalized evidence for one text post's parts. The
// history callback has deliveryCallbacks' contract. The post callback receives
// the conversation and key the executor is writing and the content part built
// for exactly that key; it reports the outcome as a deliveryResult.
type postPartsCallbacks struct {
	history func(context.Context, surface.Conversation, string) (deliveryHistory, error)
	post    func(context.Context, surface.Conversation, string, postContent) (deliveryResult, error)
}

// postPartsResult reports what one call confirmed. Refs is the confirmed
// prefix, in part order. Complete is set only when every part is confirmed and
// never together with an error; empty text has no parts and is Complete.
type postPartsResult struct {
	Refs     []surface.MessageRef
	Parts    int
	Complete bool
}

// postPartError names the first unconfirmed part. Parts before it are
// confirmed; it and every later part were not confirmed by this call, and no
// later part was started.
type postPartError struct {
	Part int
	Err  error
}

func (e *postPartError) Error() string {
	return fmt.Sprintf("slack: post part %d not confirmed: %v", e.Part, e.Err)
}

func (e *postPartError) Unwrap() error { return e.Err }

// deliverPostParts delivers the text subset of a post as ordered parts, one
// delivery key per part, through e. Every target, key and callback is checked
// before any callback runs: a malformed input or a repeated key invokes none.
//
// Parts are delivered strictly in order, each through e.deliver, and the call
// stops at the first part that is refused, canceled or not confirmed. It never
// retries and never derives keys. A later explicit call with the same
// conversation, text and keys reuses the parts e already confirmed and
// reconciles the unconfirmed part before writing it again.
//
// The caller owns the key-to-content binding: a key names one part of one post
// forever. Repeating a call must pass the same text and keys in the same order,
// and a key must never be reused for different content. Reconciliation matches
// keys, not content, so a changed binding would reuse or skip the wrong part.
//
// Parts are not atomic with respect to other posts: another delivery to the
// same conversation may be admitted between two parts. Pacing, choices, files
// and notification options belong to the parent integration.
func deliverPostParts(ctx context.Context, e *deliveryExecutor, conv surface.Conversation, text string, keys []string, callbacks postPartsCallbacks) (postPartsResult, error) {
	if e == nil || e.queue == nil || callbacks.history == nil || callbacks.post == nil {
		return postPartsResult{}, errors.New("slack: post parts require an executor and callbacks")
	}
	parts, err := buildPostContent(conv, text, keys)
	if err != nil {
		return postPartsResult{}, err
	}
	seen := make(map[string]bool, len(keys))
	for i, key := range keys {
		if seen[key] {
			return postPartsResult{}, fmt.Errorf("slack: post part %d repeats a delivery key", i)
		}
		seen[key] = true
	}
	result := postPartsResult{Parts: len(parts)}
	for i, part := range parts {
		ref, err := e.deliver(ctx, conv, keys[i], postPartCallbacks(conv, keys[i], part, callbacks))
		if err == nil && (ref.Conv != conv || ref.ID == "") {
			err = errDeliveryUncertain
		}
		if err != nil {
			return result, &postPartError{Part: i, Err: err}
		}
		result.Refs = append(result.Refs, ref)
	}
	result.Complete = true
	return result, nil
}

// postPartCallbacks binds one part to the single-key executor. The executor
// passes back the identity it plans for; anything else is refused before the
// caller's post callback can write.
func postPartCallbacks(conv surface.Conversation, key string, part postContent, callbacks postPartsCallbacks) deliveryCallbacks {
	return deliveryCallbacks{
		history: callbacks.history,
		post: func(ctx context.Context, got surface.Conversation, gotKey string) (deliveryResult, error) {
			if got != conv || gotKey != key {
				return deliveryResult{}, errDeliveryTicket
			}
			return callbacks.post(ctx, conv, key, part)
		},
	}
}
