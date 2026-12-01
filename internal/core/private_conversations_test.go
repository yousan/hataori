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
					k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{key: "new"}, private: true}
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

func TestPrivateConversationLayoutHidesNameAndURLFromOtherSessions(t *testing.T) {
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "private")
	k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{key: "new"}, private: true}
	publisher := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpName})
	if err := publisher.SetLayout(t.Context(), "chat", []control.LayoutGroup{{ID: "group", Channels: []control.LayoutChannel{{ID: "s", Threads: []control.LayoutThread{{ID: "private", Name: "private title", URL: "https://example.invalid/private-title"}}}}}}); err != nil {
		t.Fatal(err)
	}
	for _, caller := range []control.Caller{
		{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: 999},
		{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, Limit: &control.Limit{Operations: []string{"Layout"}}},
	} {
		layouts, err := k.core.As(caller).Layout(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(layouts) != 1 || len(layouts[0].Groups) != 1 || len(layouts[0].Groups[0].Channels) != 1 || len(layouts[0].Groups[0].Channels[0].Threads) != 0 {
			t.Fatalf("private layout leaked: %+v", layouts)
		}
	}
	own := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: id})
	layouts, err := own.Layout(t.Context())
	if err != nil || layouts[0].Groups[0].Channels[0].Threads[0].Name != "private title" {
		t.Fatalf("own layout %+v, %v", layouts, err)
	}
}

func TestOtherSessionCannotPublishPrivateThreadLink(t *testing.T) {
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "private")
	k.core.Owners["chat"] = privateTestOwner{ScopeOwner: fakeOwner{key: "new"}, private: true}
	sc := k.core.Scopes["s"]
	sc.ShowIn = []string{"chat:other"}
	k.core.Scopes["s"] = sc
	for _, caller := range []control.Caller{
		{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpSend, AsksIn: 999},
		{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpSend, Limit: &control.Limit{Operations: []string{"Link"}}},
	} {
		_, err := k.core.As(caller).Link(t.Context(), id, control.LinkRef{Client: "chat", Channel: "other"})
		if !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("private publication: %v", err)
		}
	}
	var n int
	if err := k.core.Store.DB.QueryRow(`SELECT count(*) FROM links WHERE thread_id=?`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("links %d, %v", n, err)
	}
}
