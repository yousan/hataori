package people_test

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/people"
)

func TestOwnerAssociationPreservesLanguageSelection(t *testing.T) {
	base := people.New([]people.Person{
		{Name: "owner", IDs: []string{"other:owner"}, Language: "en"},
		{Name: "member", IDs: []string{"chat:member"}, Language: "ja"},
		{Name: "inherited", IDs: []string{"chat:inherited"}},
		{Name: "outside", IDs: []string{"chat:outside"}, Language: "en"},
	}, "owner", map[string][]string{"work": {"member", "inherited"}})
	originalIDs := base.Identities("owner")
	next, err := base.WithOwnerID("chat:verified")
	if err != nil {
		t.Fatal(err)
	}
	again, err := next.WithOwnerID("chat:verified")
	if err != nil {
		t.Fatal(err)
	}
	third, err := next.WithOwnerID("third:verified")
	if err != nil {
		t.Fatal(err)
	}
	for _, instance := range []string{"ja", "en"} {
		for _, directory := range []*people.Directory{base, next, again, third} {
			front := &chat.FrontEnd{Language: instance, People: directory}
			for _, name := range []string{"owner", "member", "inherited", "outside", "", "unknown"} {
				want := instance
				switch name {
				case "owner", "outside":
					want = "en"
				case "member":
					want = "ja"
				}
				got, err := front.MessageLanguage(name)
				if err != nil || got != want {
					t.Fatalf("instance %s, recipient %q after association: got %q, %v; want %q", instance, name, got, err, want)
				}
			}
		}
	}
	for _, directory := range []*people.Directory{next, again, third} {
		if directory.Owner() != base.Owner() || !reflect.DeepEqual(directory.Of("work"), base.Of("work")) {
			t.Fatal("association changed the owner or scope members")
		}
		for _, name := range []string{"owner", "member", "inherited", "outside", "", "unknown"} {
			if directory.Listed(name) != base.Listed(name) || directory.Language(name) != base.Language(name) {
				t.Fatalf("association changed person %q", name)
			}
			for _, scope := range []string{"work", "elsewhere", ""} {
				if directory.May(name, scope) != base.May(name, scope) {
					t.Fatalf("association changed authorization for %q in %q", name, scope)
				}
			}
			for _, id := range base.Identities(name) {
				if got, ok := directory.Resolve(id); !ok || got != name {
					t.Fatalf("association changed identity %q", id)
				}
			}
		}
		if got, ok := directory.Resolve("chat:verified"); !ok || got != "owner" {
			t.Fatal("verified identity was not associated with the existing owner")
		}
		if _, err := directory.WithOwnerID("chat:replacement"); err == nil {
			t.Fatal("association replaced an existing owner identity")
		}
	}
	if _, err := base.WithOwnerID("chat:member"); err == nil {
		t.Fatal("association elevated another person's identity")
	}
	if !reflect.DeepEqual(base.Identities("owner"), originalIDs) {
		t.Fatal("association changed the original owner identities")
	}
	if !reflect.DeepEqual(next.Identities("owner"), []string{"other:owner", "chat:verified"}) || !reflect.DeepEqual(again.Identities("owner"), next.Identities("owner")) {
		t.Fatal("association changed the earlier copy or duplicated an identity")
	}
	for _, directory := range []*people.Directory{base, next, again} {
		if _, ok := directory.Resolve("third:verified"); ok {
			t.Fatal("association mutated an earlier directory")
		}
	}
	if _, ok := base.Resolve("chat:verified"); ok {
		t.Fatal("association mutated the original directory")
	}
}
