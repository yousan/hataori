package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

type fixtureSetup struct {
	calls  int
	denied bool
}

func (s *fixtureSetup) Authorize(context.Context, control.Caller) error {
	if s.denied {
		return control.ErrForbidden
	}
	return nil
}
func (s *fixtureSetup) Handle(_ context.Context, _ control.Caller, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	s.calls++
	return control.DashboardSetupStatus{State: r.Action}, nil
}

func TestDashboardSetupEveryActionUsesTheSameOwnerPermission(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	s := &fixtureSetup{}
	f.core.Setup = s
	for _, action := range []string{"help", "plan", "apply", "status", "resume", "cancel"} {
		for _, caller := range []control.Caller{{Principal: "owner", May: all | control.OpSignIn}, {Principal: "other", May: control.OpSetup}, {May: control.OpSetup}, {Principal: "owner", May: control.OpSetup, Limit: &control.Limit{Operations: []string{"SignInLink"}}}} {
			if _, err := f.core.As(caller).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); !errors.Is(err, control.ErrForbidden) {
				t.Fatalf("%s bypassed owner/operation boundary", action)
			}
		}
		if _, err := f.core.As(control.Caller{Principal: "owner", May: control.OpSetup}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	if s.calls != 6 {
		t.Fatalf("denied calls reached setup: %d", s.calls)
	}
	var made []string
	f.core.SignIn = fakeSignIn{people: &made}
	s.denied = true
	if _, err := f.core.As(control.Caller{Principal: "owner", May: control.OpSignIn}).SignInLink(context.Background(), control.WayLocal); !errors.Is(err, control.ErrForbidden) || len(made) != 0 {
		t.Fatal("old daemon authority minted after current access changed")
	}
}

func TestDashboardMemberRequestClassDoesNotConferSetupOrSignIn(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	s := &fixtureSetup{}
	f.core.Setup = s
	for _, action := range []string{"request", "request-status", "request-resume"} {
		caller := control.Caller{Principal: "other", May: control.OpDashboardRequest, Scopes: []string{"s"}}
		if _, e := f.core.As(caller).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); e != nil {
			t.Fatal("shared pending operation did not route member class")
		}
		caller.Limit = &control.Limit{Operations: []string{"SignInLink"}}
		if _, e := f.core.As(caller).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); !errors.Is(e, control.ErrForbidden) {
			t.Fatal("member request bypassed operation limit")
		}
		caller.Limit = nil
		caller.May = control.OpSetup
		if _, e := f.core.As(caller).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); !errors.Is(e, control.ErrForbidden) {
			t.Fatal("owner setup class became a member request grant")
		}
	}
	member := control.Caller{Principal: "other", May: control.OpDashboardRequest, Scopes: []string{"s"}}
	for _, action := range []string{"help", "plan", "apply", "status", "resume", "cancel"} {
		if _, e := f.core.As(member).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); !errors.Is(e, control.ErrForbidden) {
			t.Fatal("member request class acquired owner setup")
		}
	}
	if _, e := f.core.As(member).SignInLink(context.Background(), control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("member request class acquired sign-in")
	}
}

func TestDashboardDecisionsRequireOwnerAndTheirOwnOperationClass(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	s := &fixtureSetup{}
	f.core.Setup = s
	for _, action := range []string{"request-review", "approve", "deny", "revoke"} {
		for _, actor := range []control.Caller{{Principal: "other", May: control.OpDashboardDecision}, {Principal: "owner", May: control.OpSetup}, {Principal: "owner", May: control.OpDashboardRequest}, {Principal: "owner", May: control.OpDashboardDecision, Limit: &control.Limit{Operations: []string{"SignInLink"}}}} {
			if _, e := f.core.As(actor).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); !errors.Is(e, control.ErrForbidden) {
				t.Fatal("decision bypassed owner/class/operation limit")
			}
		}
		if _, e := f.core.As(control.Caller{Principal: "owner", May: control.OpDashboardDecision}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); e != nil {
			t.Fatal(e)
		}
	}
	if s.calls != 4 {
		t.Fatal("denied decision reached service")
	}
}
