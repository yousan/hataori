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
