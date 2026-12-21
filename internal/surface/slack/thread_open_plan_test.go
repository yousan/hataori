package slack

import (
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Fixtures are normalized domain inputs, not transport payloads.
func threadOpenFixture(thread bool) threadOpenRequest {
	trigger := threadOpenReference{"workspace", surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "message"}}
	root := trigger
	if thread {
		trigger.Ref.Conv.Thread = "root"
		root.Ref.ID = "root"
	}
	return threadOpenRequest{
		Workspace: "workspace", Channel: "channel", Operation: "operation",
		Trigger: &trigger, Binding: &threadOpenRootBinding{Trigger: trigger, Root: root},
	}
}

func threadOpenControl() threadOpenRequest {
	return threadOpenRequest{Workspace: "workspace", Channel: "channel", Operation: "operation"}
}

func threadOpenReceipt() threadOpenParentReceipt {
	return threadOpenParentReceipt{
		Workspace: "workspace", Channel: "channel", Operation: "operation", Confirmed: true,
		Parent: surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "parent"},
	}
}

func TestThreadOpenReusesExactTriggerRoot(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		request := threadOpenFixture(threaded)
		var p threadOpenPlanner
		want := threadOpenAdvice{
			Action: threadOpenReuse, Workspace: request.Workspace, Operation: request.Operation,
			Conv: surface.Conversation{Channel: request.Channel, Thread: request.Binding.Root.Ref.ID},
		}
		for range 3 {
			if got := p.plan(request, nil); got != want {
				t.Fatalf("threaded %v: %+v != %+v", threaded, got, want)
			}
		}
	}
}

func TestThreadOpenControlNeedsParentAndReusesReceipt(t *testing.T) {
	request := threadOpenControl()
	var p threadOpenPlanner
	want := threadOpenAdvice{
		Action: threadOpenNeedsParent, Workspace: request.Workspace, Operation: request.Operation,
		Conv: surface.Conversation{Channel: request.Channel},
	}
	for range 2 {
		if got := p.plan(request, nil); got != want {
			t.Fatalf("control advice: %+v", got)
		}
	}
	receipt := threadOpenReceipt()
	want.Action, want.Conv.Thread = threadOpenReuse, receipt.Parent.ID
	for _, supplied := range []*threadOpenParentReceipt{&receipt, &receipt, nil} {
		if got := p.plan(request, supplied); got != want {
			t.Fatalf("confirmed parent reuse: %+v", got)
		}
	}
	// A previously confirmed receipt can also be supplied on first planning.
	var recovered threadOpenPlanner
	if got := recovered.plan(request, &receipt); got != want {
		t.Fatalf("recovered parent: %+v", got)
	}
}

func TestThreadOpenRefusesMissingOrContradictoryRoots(t *testing.T) {
	changes := map[string]func(*threadOpenRequest){
		"missing binding":         func(r *threadOpenRequest) { r.Binding = nil },
		"trigger workspace":       func(r *threadOpenRequest) { r.Trigger.Workspace = "other" },
		"trigger channel":         func(r *threadOpenRequest) { r.Trigger.Ref.Conv.Channel = "other" },
		"missing trigger message": func(r *threadOpenRequest) { r.Trigger.Ref.ID = "" },
		"binding trigger":         func(r *threadOpenRequest) { r.Binding.Trigger.Ref.ID = "other" },
		"binding trigger root":    func(r *threadOpenRequest) { r.Binding.Trigger.Ref.Conv.Thread = "other" },
		"root workspace":          func(r *threadOpenRequest) { r.Binding.Root.Workspace = "other" },
		"root channel":            func(r *threadOpenRequest) { r.Binding.Root.Ref.Conv.Channel = "other" },
		"root is reply":           func(r *threadOpenRequest) { r.Binding.Root.Ref.Conv.Thread = "other" },
		"missing root":            func(r *threadOpenRequest) { r.Binding.Root.Ref.ID = "" },
		"wrong root":              func(r *threadOpenRequest) { r.Binding.Root.Ref.ID = "other" },
		"missing trigger":         func(r *threadOpenRequest) { r.Trigger = nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			for _, threaded := range []bool{false, true} {
				request := threadOpenFixture(threaded)
				change(&request)
				var p threadOpenPlanner
				assertThreadOpenRefused(t, p.plan(request, nil))
				assertThreadOpenRefused(t, p.plan(request, nil))
				// A refused trigger must not become a new control-start parent.
				assertThreadOpenRefused(t, p.plan(threadOpenControl(), nil))
			}
		})
	}
	request := threadOpenFixture(true)
	receipt := threadOpenReceipt()
	var p threadOpenPlanner
	assertThreadOpenRefused(t, p.plan(request, &receipt))
}

// A trigger from another workspace refuses even when its binding names that
// same foreign trigger, so only the trigger-workspace check can refuse it.
func TestThreadOpenRefusesForeignWorkspaceTrigger(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		request := threadOpenFixture(threaded)
		request.Trigger.Workspace = "other"
		request.Binding.Trigger.Workspace = "other"
		var p threadOpenPlanner
		got := p.plan(request, nil)
		assertThreadOpenRefused(t, got)
		if got.Reason != "invalid_root_binding" {
			t.Fatalf("threaded %v: reason %q, want invalid_root_binding", threaded, got.Reason)
		}
	}
}

func TestThreadOpenBindsOperationAndSnapshotsReferences(t *testing.T) {
	changes := map[string]func(*threadOpenRequest){
		"workspace": func(r *threadOpenRequest) { r.Workspace = "other" },
		"channel":   func(r *threadOpenRequest) { r.Channel = "other" },
		"key":       func(r *threadOpenRequest) { r.Operation = "other" },
		"trigger":   func(r *threadOpenRequest) { r.Trigger.Ref.ID = "other" },
		"root":      func(r *threadOpenRequest) { r.Binding.Root.Ref.ID = "other" },
		"control":   func(r *threadOpenRequest) { r.Trigger, r.Binding = nil, nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			request := threadOpenFixture(true)
			var p threadOpenPlanner
			if got := p.plan(request, nil); got.Action != threadOpenReuse {
				t.Fatalf("initial plan: %+v", got)
			}
			change(&request)
			assertThreadOpenRefused(t, p.plan(request, nil))
		})
	}
	var p threadOpenPlanner
	request := threadOpenControl()
	p.plan(request, nil)
	request.Operation = "other"
	receipt := threadOpenReceipt()
	receipt.Operation = request.Operation
	assertThreadOpenRefused(t, p.plan(request, &receipt))
}

func TestThreadOpenConflictingAndUnconfirmedReceiptsRefuse(t *testing.T) {
	changes := map[string]func(*threadOpenParentReceipt){
		"unconfirmed": func(r *threadOpenParentReceipt) { r.Confirmed = false },
		"workspace":   func(r *threadOpenParentReceipt) { r.Workspace = "other" },
		"channel":     func(r *threadOpenParentReceipt) { r.Channel = "other" },
		"operation":   func(r *threadOpenParentReceipt) { r.Operation = "other" },
		"ref channel": func(r *threadOpenParentReceipt) { r.Parent.Conv.Channel = "other" },
		"ref thread":  func(r *threadOpenParentReceipt) { r.Parent.Conv.Thread = "other" },
		"empty ref":   func(r *threadOpenParentReceipt) { r.Parent.ID = "" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			for _, withPrior := range []bool{false, true} {
				var p threadOpenPlanner
				request, receipt := threadOpenControl(), threadOpenReceipt()
				if withPrior {
					p.plan(request, &receipt)
				}
				change(&receipt)
				assertThreadOpenRefused(t, p.plan(request, &receipt))
				assertThreadOpenRefused(t, p.plan(request, nil))
				valid := threadOpenReceipt()
				assertThreadOpenRefused(t, p.plan(request, &valid))
			}
		})
	}
	var p threadOpenPlanner
	request, receipt := threadOpenControl(), threadOpenReceipt()
	p.plan(request, &receipt)
	receipt.Parent.ID = "different-parent"
	assertThreadOpenRefused(t, p.plan(request, &receipt))
	assertThreadOpenRefused(t, p.plan(request, nil))
}

func TestThreadOpenInvalidOperationsRefuse(t *testing.T) {
	for _, request := range []threadOpenRequest{
		{}, {Channel: "channel", Operation: "operation"},
		{Workspace: "workspace", Operation: "operation"},
		{Workspace: "workspace", Channel: "channel"},
	} {
		var p threadOpenPlanner
		assertThreadOpenRefused(t, p.plan(request, nil))
	}
}

func assertThreadOpenRefused(t *testing.T, advice threadOpenAdvice) {
	t.Helper()
	if advice.Action != threadOpenRefuse || advice.Reason == "" || advice.Workspace != "" || advice.Operation != "" || advice.Conv != (surface.Conversation{}) {
		t.Fatalf("expected fixed refusal with no posting target: %+v", advice)
	}
}
