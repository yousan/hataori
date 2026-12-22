package chat

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type modelAPIStub struct {
	control.API
	view    control.ModelPreferenceView
	read    []control.ModelTarget
	changes []control.ModelPreferenceChange
	err     error
}

func (s *modelAPIStub) ModelPreferences(_ context.Context, target control.ModelTarget) (control.ModelPreferenceView, error) {
	s.read = append(s.read, target)
	return s.view, s.err
}

func (s *modelAPIStub) SetModelPreferences(_ context.Context, change control.ModelPreferenceChange) (control.ModelPreferenceView, error) {
	s.changes = append(s.changes, change)
	return s.view, s.err
}

func TestModelCommandBindsHumanAndKeepsReadbackPrivate(t *testing.T) {
	f := newFront(t, workspaces{})
	stub := &modelAPIStub{view: control.ModelPreferenceView{Target: control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: channel}, Agent: "fixture",
		Model:         control.ModelPreferenceField{Stored: "private-model", Configured: "inherited-model", Requested: "private-model", Source: "stored ordinary override"},
		ResolvedModel: "private-model", ResolvedEffort: "low", Compatibility: "supported", Applicability: "future ordinary starts only", Version: "private-version"}}
	var caller control.Caller
	f.fe.API = func(c control.Caller) control.API {
		caller = c
		stub.API = f.core.As(c)
		return stub
	}
	f.command(chanConv, fake.Person(owner), "read-model", modelCommand, surface.Arg{Name: "target", Value: "scope"})
	if len(stub.read) != 1 || stub.read[0] != stub.view.Target || len(stub.changes) != 0 || caller.From != "chat:"+owner ||
		caller.Principal != "" || caller.May != control.OpRead|control.OpModelControl || !reflect.DeepEqual(caller.Scopes, []string{channel}) {
		t.Fatalf("frontend changed authority or mutated a read: %+v, %+v", caller, stub)
	}
	direct, err := f.driver.OpenDirect(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	posts := postsIn(f.driver, direct)
	if len(posts) != 1 || !strings.Contains(posts[0], `stored="private-model"`) || !strings.Contains(posts[0], "private-version") || !strings.Contains(posts[0], "future ordinary starts only") {
		t.Fatalf("missing exact private readback: %q", posts)
	}
	f.settled(t, chanConv)
	if text := strings.Join(postsIn(f.driver, chanConv), "\n") + strings.Join(f.log.lines(), "\n"); strings.Contains(text, "private-model") || strings.Contains(text, "private-version") {
		t.Fatal("readback escaped the private reply")
	}
	f.command(chanConv, fake.Webhook(owner), "hook-model", modelCommand, surface.Arg{Name: "target", Value: "scope"})
	if len(stub.read) != 1 || len(stub.changes) != 0 {
		t.Fatal("webhook impersonated a human with the same ID")
	}
}

func TestModelCommandExplicitFieldsVersionsAndNoFallback(t *testing.T) {
	f := newFront(t, workspaces{})
	stub := &modelAPIStub{}
	f.fe.API = func(c control.Caller) control.API { stub.API = f.core.As(c); return stub }
	args := []surface.Arg{{Name: "target", Value: "scope"}, {Name: "action", Value: "set"}, {Name: "model", Value: "exact-model"}, {Name: "version", Value: "exact-version"}}
	command := f.command(chanConv, fake.Person(owner), "write-model", modelCommand, args...)
	f.fe.Command(command)
	if len(stub.changes) != 2 || !reflect.DeepEqual(stub.changes[0], stub.changes[1]) {
		t.Fatalf("redelivery changed the CAS/idempotency payload: %+v", stub.changes)
	}
	change := stub.changes[0]
	if change.Model == nil || *change.Model != "exact-model" || change.Effort != nil || change.Version != "exact-version" || change.Key == "" || change.Target.Scope != channel {
		t.Fatalf("explicit model did not preserve omitted effort: %+v", change)
	}
	f.command(chanConv, fake.Person(owner), "clear-model", modelCommand, surface.Arg{Name: "target", Value: "scope"}, surface.Arg{Name: "action", Value: "clear"}, surface.Arg{Name: "field", Value: "model"}, surface.Arg{Name: "version", Value: "v2"})
	change = stub.changes[2]
	if change.Model == nil || *change.Model != "" || change.Effort != nil || change.Version != "v2" {
		t.Fatalf("clear reset another field: %+v", change)
	}
	for _, text := range []string{
		"!go model target:thread action:set model:other",
		"!go model target:supervisor action:read",
		"!go model target:scope model:other",  // read with a mutation field
		"!go model target:scope action:clear", // no explicit field
		"!go model target:scope action:set model:a model:b",
		"!go model malformed command",
	} {
		f.deliver(chanConv, fake.Person(owner), text)
	}
	if len(stub.changes) != 3 || len(stub.read) != 0 || len(f.runner.all()) != 0 || len(f.runner.handed()) != 0 || len(f.threads()) != 0 {
		t.Fatal("unsupported or malformed command fell through to a mutation/agent")
	}
}

func TestModelCommandRefusalAndDeliveryFailureHideValues(t *testing.T) {
	for _, failure := range []error{control.ErrForbidden, control.ErrNotSupported, control.ErrModelPreferenceConflict, control.ErrModelSelectionUnknown, control.ErrModelSelectionUnsupported, errors.New("private server error")} {
		f := newFront(t, workspaces{})
		stub := &modelAPIStub{err: failure, view: control.ModelPreferenceView{ResolvedModel: "private-model"}}
		f.fe.API = func(c control.Caller) control.API { stub.API = f.core.As(c); return stub }
		f.command(chanConv, fake.Person(owner), "refused", modelCommand, surface.Arg{Name: "target", Value: "scope"})
		direct, _ := f.driver.OpenDirect(context.Background(), owner)
		if text := strings.Join(postsIn(f.driver, direct), "\n"); strings.Contains(text, "private-model") || strings.Contains(text, "private server error") {
			t.Fatal("refusal leaked a partial view or internal error")
		}
		stub.err = nil
		f.driver.Fail(fake.OpOpenDirect, 1, errors.New("private transport error"))
		f.command(chanConv, fake.Person(owner), "undelivered", modelCommand, surface.Arg{Name: "target", Value: "scope"})
		f.settled(t, chanConv)
		if text := strings.Join(postsIn(f.driver, chanConv), "\n") + strings.Join(f.log.lines(), "\n"); strings.Contains(text, "private-model") || strings.Contains(text, "private transport error") {
			t.Fatal("private delivery failure leaked values")
		}
	}
}
