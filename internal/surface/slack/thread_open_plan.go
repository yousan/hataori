package slack

import "github.com/yousan/hataori/internal/surface"

// References and bindings are supplied authenticated, normalized facts. This
// helper neither decodes timestamps nor establishes service authorship/scope.
type threadOpenReference struct {
	Workspace string
	Ref       surface.MessageRef
}

// Root is canonical: its conversation names the channel (Thread is empty) and
// its message ID names the root. Trigger must match the exact supplied trigger.
type threadOpenRootBinding struct {
	Trigger threadOpenReference
	Root    threadOpenReference
}

type threadOpenRequest struct {
	Workspace string
	Channel   string
	Operation string // stable, opaque, nonsecret operation key
	Trigger   *threadOpenReference
	Binding   *threadOpenRootBinding
}

type threadOpenParentReceipt struct {
	Workspace string
	Channel   string
	Operation string
	Confirmed bool
	Parent    surface.MessageRef // canonical channel message, not a reply
}

type threadOpenAction uint8

const (
	threadOpenRefuse threadOpenAction = iota
	threadOpenReuse
	threadOpenNeedsParent
)

type threadOpenAdvice struct {
	Action    threadOpenAction
	Workspace string
	Operation string
	Conv      surface.Conversation
	Reason    string // fixed refusal reason only
}

// A value snapshot prevents a caller's pointer edits from changing the binding.
type threadOpenIdentity struct {
	workspace, channel, operation string
	hasTrigger, hasBinding        bool
	trigger                       threadOpenReference
	binding                       threadOpenRootBinding
}

func (r threadOpenRequest) identity() threadOpenIdentity {
	id := threadOpenIdentity{workspace: r.Workspace, channel: r.Channel, operation: r.Operation}
	if r.Trigger != nil {
		id.hasTrigger, id.trigger = true, *r.Trigger
	}
	if r.Binding != nil {
		id.hasBinding, id.binding = true, *r.Binding
	}
	return id
}

// threadOpenPlanner holds one operation's normalized identity and confirmed
// parent receipt in memory. Its zero value is ready; the caller serializes use.
// The first request is bound even if malformed, so a missing/uncertain trigger
// cannot later be replaced with a control start. A different request refuses.
// Conflicting/unconfirmed receipts poison this plan rather than permit a new
// parent or select arbitrarily between parents.
//
// NeedsParent is advice for the exact key, not an issued post, permission to
// repeat a post or proof that a post was sent. Repeated planning can return it
// again. Integration must keep the binding across recovery and own all posting,
// metadata reconciliation and network concurrency (#1274); a new planner does
// not prove that an earlier post failed. No transport or durable state is here.
type threadOpenPlanner struct {
	bound   bool
	id      threadOpenIdentity
	parent  surface.MessageRef
	refused bool
}

func (p *threadOpenPlanner) plan(request threadOpenRequest, receipt *threadOpenParentReceipt) threadOpenAdvice {
	id := request.identity()
	refuse := func(reason string) threadOpenAdvice {
		return threadOpenAdvice{Action: threadOpenRefuse, Reason: reason}
	}
	if !p.bound {
		p.bound, p.id = true, id
	}
	if id != p.id {
		return refuse("operation_changed")
	}
	if id.workspace == "" || id.channel == "" || id.operation == "" {
		return refuse("invalid_operation")
	}
	if p.refused {
		return refuse("parent_unresolved")
	}
	advice := threadOpenAdvice{Workspace: id.workspace, Operation: id.operation}
	if id.hasTrigger {
		if receipt != nil || !id.hasBinding {
			return refuse("invalid_root_binding")
		}
		trigger, root := id.trigger, id.binding.Root
		if trigger.Workspace != id.workspace || trigger.Ref.Conv.Channel != id.channel || trigger.Ref.ID == "" ||
			id.binding.Trigger != trigger || root.Workspace != id.workspace ||
			root.Ref.Conv != (surface.Conversation{Channel: id.channel}) || root.Ref.ID == "" {
			return refuse("invalid_root_binding")
		}
		rootID := trigger.Ref.Conv.Thread
		if rootID == "" {
			rootID = trigger.Ref.ID
		}
		if root.Ref.ID != rootID {
			return refuse("invalid_root_binding")
		}
		advice.Action = threadOpenReuse
		advice.Conv = surface.Conversation{Channel: id.channel, Thread: rootID}
		return advice
	}
	if id.hasBinding {
		return refuse("invalid_root_binding")
	}
	if receipt != nil {
		if !receipt.Confirmed || receipt.Workspace != id.workspace || receipt.Channel != id.channel ||
			receipt.Operation != id.operation || receipt.Parent.ID == "" ||
			receipt.Parent.Conv != (surface.Conversation{Channel: id.channel}) ||
			(p.parent.ID != "" && p.parent != receipt.Parent) {
			p.refused = true
			return refuse("parent_unresolved")
		}
		p.parent = receipt.Parent
	}
	if p.parent.ID != "" {
		advice.Action = threadOpenReuse
		advice.Conv = surface.Conversation{Channel: id.channel, Thread: p.parent.ID}
		return advice
	}
	advice.Action = threadOpenNeedsParent
	advice.Conv = surface.Conversation{Channel: id.channel}
	return advice
}
