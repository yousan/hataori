package people_test

import (
	"testing"

	"github.com/yousan/hataori/internal/people"
)

func TestOwnerAssociationPreservesAutomationAndLanguage(t *testing.T) {
	base := people.New([]people.Person{
		{Name: "owner", IDs: []string{"other:owner"}, Language: "en"},
		{Name: "hook", IDs: []string{"chat:hook"}, Automation: true},
		{Name: "bot", IDs: []string{"chat:bot"}, Automation: true, Language: "ja"},
		{Name: "member", IDs: []string{"chat:member"}, Language: "ja"},
		{Name: "plain", IDs: []string{"chat:plain"}},
	}, "owner", nil)
	next, err := base.WithOwnerID("chat:verified")
	if err != nil {
		t.Fatal(err)
	}
	third, err := next.WithOwnerID("third:verified")
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []*people.Directory{next, third} {
		for _, name := range []string{"owner", "hook", "bot", "member", "plain", "", "unknown"} {
			if got, want := directory.Automation(name), base.Automation(name); got != want {
				t.Errorf("Automation(%q) after association = %v, want %v", name, got, want)
			}
			if got, want := directory.Language(name), base.Language(name); got != want {
				t.Errorf("Language(%q) after association = %q, want %q", name, got, want)
			}
		}
	}
	if !base.Automation("hook") || !base.Automation("bot") || base.Automation("owner") {
		t.Fatal("base directory does not carry the configured automation annotations")
	}
}
