package slack

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

// postSubmission is one pending text post whose target, ordered parts and
// delivery keys were validated once and are retained unchanged. It removes the
// key-to-content binding that deliverPostParts asks every caller to keep:
// repeating a submission always pairs each part with the key it was built for,
// whatever the caller does with its own slices afterwards.
//
// A submission is immutable and may be delivered more than once, but only
// explicitly: deliver never retries. It holds no delivery state; the executor
// does, so retries must use the same executor.
type postSubmission struct {
	conv  surface.Conversation
	keys  []string
	parts []postContent
}

// newPostSubmission copies keys and builds the parts with buildPostContent.
// Every target, content and key check runs here, before any callback can: a
// malformed input or a repeated key returns no submission.
func newPostSubmission(conv surface.Conversation, text string, keys []string) (*postSubmission, error) {
	// Validate the copy that is retained, not the caller's slice.
	keys = append([]string(nil), keys...)
	parts, err := buildPostContent(conv, text, keys)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(keys))
	for i, key := range keys {
		if seen[key] {
			return nil, fmt.Errorf("slack: post part %d repeats a delivery key", i)
		}
		seen[key] = true
	}
	return &postSubmission{conv: conv, keys: keys, parts: parts}, nil
}

// deliver makes one explicit attempt at the submission through e, with
// deliverPostParts' ordering and result contract: parts go in order, each
// through e.deliver, and the attempt stops at the first part that is refused,
// canceled or not confirmed. A later explicit call reuses the parts e already
// confirmed and reconciles the unconfirmed part before writing it again.
//
// Each post callback receives its own copy of the retained part, so a callback
// that modifies the content it was given cannot change a later attempt.
func (s *postSubmission) deliver(ctx context.Context, e *deliveryExecutor, callbacks postPartsCallbacks) (postPartsResult, error) {
	if s == nil || e == nil || e.queue == nil || callbacks.history == nil || callbacks.post == nil {
		return postPartsResult{}, errors.New("slack: post submission requires a submission, an executor and callbacks")
	}
	result := postPartsResult{Parts: len(s.parts)}
	for i, part := range s.parts {
		key := s.keys[i]
		ref, err := e.deliver(ctx, s.conv, key, postPartCallbacks(s.conv, key, clonePostContent(part), callbacks))
		if err == nil && (ref.Conv != s.conv || ref.ID == "") {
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

// clonePostContent copies the slices a postContent shares with its source.
func clonePostContent(p postContent) postContent {
	p.Blocks = append([]postMarkdownBlock(nil), p.Blocks...)
	p.Metadata = append([]byte(nil), p.Metadata...)
	return p
}
