package slack

import (
	"context"
	"errors"
	"sync"

	"github.com/yousan/hataori/internal/surface"
)

var errThreadOpenRefused = errors.New("slack: thread open identity or parent is unresolved")

// threadOpenExecutor binds one operation to a workspace/channel and joins the
// normalized root planner to a workspace's existing delivery executor. Keep both
// executors across reconnects; neither provides durable recovery after restart.
// The delivery executor and callbacks must belong to the requested workspace.
// Callbacks obey deliveryExecutor's evidence, cancellation and queue contracts.
// Concurrent calls are safe; no callback runs under the planner mutex.
type threadOpenExecutor struct {
	mu       sync.Mutex
	planner  threadOpenPlanner
	delivery *deliveryExecutor
}

func (e *threadOpenExecutor) open(ctx context.Context, request threadOpenRequest, callbacks deliveryCallbacks) (surface.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return surface.Conversation{}, err
	}
	// Retain values across callbacks rather than reread caller-owned pointers.
	if request.Trigger != nil {
		trigger := *request.Trigger
		request.Trigger = &trigger
	}
	if request.Binding != nil {
		binding := *request.Binding
		request.Binding = &binding
	}
	e.mu.Lock()
	advice := e.planner.plan(request, nil)
	e.mu.Unlock()
	switch advice.Action {
	case threadOpenReuse:
		return advice.Conv, nil
	case threadOpenNeedsParent:
		if e.delivery == nil {
			return surface.Conversation{}, errThreadOpenRefused
		}
	default:
		return surface.Conversation{}, errThreadOpenRefused
	}

	parent, err := e.delivery.deliver(ctx, advice.Conv, advice.Operation, callbacks)
	if err != nil {
		return surface.Conversation{}, err
	}
	if err := ctx.Err(); err != nil {
		return surface.Conversation{}, err
	}
	// Only a confirmed delivery may become a canonical channel-parent receipt.
	// The root planner independently checks the complete operation identity and
	// rejects a reply or a conflicting parent before exposing a conversation.
	receipt := threadOpenParentReceipt{
		Workspace: advice.Workspace, Channel: advice.Conv.Channel,
		Operation: advice.Operation, Confirmed: true, Parent: parent,
	}
	e.mu.Lock()
	advice = e.planner.plan(request, &receipt)
	e.mu.Unlock()
	if advice.Action != threadOpenReuse {
		return surface.Conversation{}, errThreadOpenRefused
	}
	return advice.Conv, nil
}
