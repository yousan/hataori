package slack

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/yousan/hataori/internal/surface"
)

type directOpenIdentity struct {
	Workspace string
	Person    string
}

// directOpenResult contains trusted normalized facts for the issued request.
// Integration must establish Direct and Confirmed from authoritative evidence;
// neither flag nor either identity may be inferred from an opaque channel ID.
// An uncertain outcome must leave Confirmed false or return an error.
type directOpenResult struct {
	Identity  directOpenIdentity
	Conv      surface.Conversation
	Direct    bool
	Confirmed bool
}

// directOpenCallback must honor ctx and support concurrent calls. The helper
// performs no retries and never treats a conversation returned with an error as
// confirmation. This contract neither decodes service output nor opens a socket.
type directOpenCallback func(context.Context, directOpenIdentity) (directOpenResult, error)

// directOpener retains confirmed bindings for one configured workspace during
// its lifetime. Configuration is fixed at construction. Its zero value refuses
// opens. It is safe for concurrent use; callbacks run outside the binding lock.
// Separate instances have independent evidence, not a durable/shared registry.
type directOpener struct {
	workspace string
	callback  directOpenCallback
	mu        sync.Mutex
	byPerson  map[string]surface.Conversation
	byConv    map[surface.Conversation]string
}

func newDirectOpener(workspace string, callback directOpenCallback) (*directOpener, error) {
	if workspace == "" || callback == nil {
		return nil, errors.New("slack: direct open requires a configured workspace and callback")
	}
	return &directOpener{workspace: workspace, callback: callback}, nil
}

func (o *directOpener) open(ctx context.Context, person string) (surface.Conversation, error) {
	if o.workspace == "" || o.callback == nil || person == "" {
		return surface.Conversation{}, errors.New("slack: direct open requires workspace and person identity")
	}
	o.mu.Lock()
	if err := ctx.Err(); err != nil {
		o.mu.Unlock()
		return surface.Conversation{}, err
	}
	known, exists := o.byPerson[person]
	o.mu.Unlock()
	if exists {
		return known, nil
	}
	id := directOpenIdentity{Workspace: o.workspace, Person: person}
	result, err := o.callback(ctx, id)
	if err != nil {
		return surface.Conversation{}, fmt.Errorf("slack: direct open: %w", err)
	}
	if result.Identity != id || !result.Confirmed || !result.Direct || result.Conv.Channel == "" || result.Conv.Thread != "" {
		return surface.Conversation{}, errors.New("slack: unconfirmed or mismatched direct conversation")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	// This serialized commit is the confirmation boundary. A cancelled caller
	// cannot add evidence or reuse a concurrent caller's successful result.
	if err := ctx.Err(); err != nil {
		return surface.Conversation{}, err
	}
	if known, exists := o.byPerson[person]; exists && known != result.Conv {
		return surface.Conversation{}, errors.New("slack: conflicting direct conversation for person")
	}
	if owner, exists := o.byConv[result.Conv]; exists && owner != person {
		return surface.Conversation{}, errors.New("slack: direct conversation already bound to another person")
	}
	if o.byPerson == nil {
		o.byPerson = make(map[string]surface.Conversation)
		o.byConv = make(map[surface.Conversation]string)
	}
	o.byPerson[person], o.byConv[result.Conv] = result.Conv, person
	return result.Conv, nil
}
