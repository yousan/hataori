package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// The existing core fixture opens public test conversations. Production
// owners without this capability continue to fail closed for session reads.
func (fakeOwner) PrivateLink(context.Context, control.LinkRef) (bool, error) { return false, nil }

type privateTestOwner struct {
	control.ScopeOwner
	private bool
	err     error
}

func (o privateTestOwner) PrivateLink(context.Context, control.LinkRef) (bool, error) {
	return o.private, o.err
}

func TestPrivateConfinedReadsFailClosedForOtherSessions(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation, control.KindLookup} {
		for _, privacy := range []string{"public", "private", "unknown", "error"} {
			t.Run(string(kind)+"/"+privacy, func(t *testing.T) {
				k := newKinds(t)
				id := k.start(t, kind, "test")
				switch privacy {
				case "public":
					k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{}}
				case "private":
					k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{}, private: true}
				case "unknown":
					k.core.Owners["chat"] = struct{ control.ScopeOwner }{fakeOwner{}}
				case "error":
					k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{}, err: context.DeadlineExceeded}
				}
				other := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: 999})
				_, err := other.Thread(t.Context(), id, 100, 100)
				hidden := privacy != "public"
				if errors.Is(err, control.ErrForbidden) != hidden || (!hidden && err != nil) {
					t.Fatalf("detail: %v, hidden=%t", err, hidden)
				}
				ts, err := other.Threads(t.Context(), control.Filter{Thread: id})
				if err != nil || len(ts) != 1 {
					t.Fatalf("list: %+v, %v", ts, err)
				}
				if ts[0].Restricted != hidden {
					t.Fatalf("summary %+v, hidden=%t", ts[0], hidden)
				}
				if hidden && (ts[0].Title != "" || ts[0].Name != "" || ts[0].Last != "" || len(ts[0].Links) != 0 || ts[0].StartedBy != "") {
					t.Fatalf("leak: %+v", ts[0])
				}
				own := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: id})
				if d, err := own.Thread(t.Context(), id, 100, 100); err != nil || d.ID != id {
					t.Fatalf("own detail: %+v, %v", d, err)
				}
			})
		}
	}
}
