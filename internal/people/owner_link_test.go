package people

import "testing"

func TestVerifiedOwnerAssociationPreservesDirectory(t *testing.T) {
	d := New([]Person{{Name: "local", IDs: []string{"other:old"}}, {Name: "guest", IDs: []string{"chat:guest"}}}, "local", map[string][]string{"work": {"guest"}})
	next, err := d.WithOwnerID("chat:verified")
	if err != nil || next.Owner() != "local" || !next.May("guest", "work") || !next.May("local", "any") {
		t.Fatal("owner or scope changed", err)
	}
	if _, ok := d.Resolve("chat:verified"); ok {
		t.Fatal("base directory mutated")
	}
	if _, err := next.WithOwnerID("chat:other"); err == nil {
		t.Fatal("existing owner replaced")
	}
	if _, err := d.WithOwnerID("chat:guest"); err == nil {
		t.Fatal("other person's identity elevated")
	}
}
