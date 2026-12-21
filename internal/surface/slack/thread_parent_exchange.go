package slack

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// These errors are fixed text: they never carry the target, the parent text or
// the operation key.
var (
	errThreadParentInvalid = errors.New("slack: thread parent requires an executor, a reconciliation callback and an exchange")
	errThreadParentContent = errors.New("slack: thread parent text must be one bounded channel post")
)

// threadParentExchange is what one control start needs to create its thread
// parent through the existing delivery executor and post exchange.
//
// Text is the parent's whole explicit content. It must format to exactly one
// part: a parent that would need several posts is refused before any callback,
// never truncated or split.
//
// Reconcile is the delivery executor's history callback, injected unchanged.
// It must return authoritative, normalized facts under deliveryHistory's
// contract. This file neither searches Slack history nor reads message
// metadata, so nothing here proves that a lost post can be recovered from
// Slack: an incomplete read refuses, and an uncertain post stays uncertain.
//
// Exchange sends one chat.postMessage body; see postExchange.
type threadParentExchange struct {
	Text      string
	Reconcile func(context.Context, surface.Conversation, string) (deliveryHistory, error)
	Exchange  postExchange
}

// openThreadParent opens the thread for request through e.
//
// A request with a trigger (and its root binding) is decided by e's planner
// alone: an established root is reused, and a contradictory one is refused,
// with no reconciliation and no exchange in either case. Its parent's text,
// reconciliation callback and exchange are never called.
//
// A control start has no trigger and names its parent by the request's
// operation key. The parent is one explicit post to the request's channel,
// never into a thread, whose delivery metadata carries exactly that key. It
// runs through e's delivery executor, which reconciles once and posts at most
// once per call, and through exchangePost, which accepts only an
// acknowledgement of that exact channel target. The planner then accepts the
// reference as the root only for this operation and only as a channel parent:
// a reply acknowledgement, another channel or key, or a malformed or lost
// response yields no conversation. Nothing is retried. A later explicit call
// reconciles again and posts again only on complete evidence that the
// earlier post did not land.
func openThreadParent(ctx context.Context, e *threadOpenExecutor, request threadOpenRequest, parent threadParentExchange) (surface.Conversation, error) {
	if e == nil {
		return surface.Conversation{}, errThreadParentInvalid
	}
	if request.Trigger != nil || request.Binding != nil {
		return e.open(ctx, request, threadParentRefusingCallbacks())
	}
	callbacks, err := threadParentCallbacks(request, parent)
	if err != nil {
		return surface.Conversation{}, err
	}
	return e.open(ctx, request, callbacks)
}

// threadParentCallbacks binds the parent's single content part to the
// channel target and operation key of request. The executor must pass back
// exactly that identity; anything else is refused before the exchange runs.
func threadParentCallbacks(request threadOpenRequest, parent threadParentExchange) (deliveryCallbacks, error) {
	if parent.Reconcile == nil || parent.Exchange == nil {
		return deliveryCallbacks{}, errThreadParentInvalid
	}
	target := surface.Conversation{Channel: request.Channel}
	// One key admits exactly one part: buildPostContent refuses text that
	// formats to none or to several.
	parts, err := buildPostContent(target, parent.Text, []string{request.Operation})
	if err != nil {
		return deliveryCallbacks{}, errThreadParentContent
	}
	return postPartCallbacks(target, request.Operation, parts[0], postPartsCallbacks{
		history: parent.Reconcile,
		post:    postExchangeCallback(parent.Exchange),
	}), nil
}

// threadParentRefusingCallbacks are given with a trigger request, which the
// planner never sends to delivery. If it did, they would refuse, not write.
func threadParentRefusingCallbacks() deliveryCallbacks {
	return deliveryCallbacks{
		history: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			return deliveryHistory{}, errThreadOpenRefused
		},
		post: func(context.Context, surface.Conversation, string) (deliveryResult, error) {
			return deliveryResult{}, errThreadOpenRefused
		},
	}
}
