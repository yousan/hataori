package control

import (
	"encoding/json"
	"testing"
)

func TestCallerStartUnlistedIsNotPersisted(t *testing.T) {
	caller := Caller{Principal: "owner", Scopes: []string{"unlisted"}, May: OpStart, StartUnlisted: true}
	data, err := json.Marshal(caller)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &encoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := encoded["StartUnlisted"]; ok {
		t.Fatal("host-only start permission entered persisted caller authority")
	}
	var restored Caller
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.StartUnlisted || restored.Principal != caller.Principal || restored.May != caller.May {
		t.Fatalf("restored caller authority: %+v", restored)
	}
	for _, name := range []string{"StartUnlisted", "startUnlisted", "start_unlisted"} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{name: true, "Principal": "owner"})
			if err != nil {
				t.Fatal(err)
			}
			var injected Caller
			if err := json.Unmarshal(data, &injected); err != nil || injected.StartUnlisted || injected.Principal != "owner" {
				t.Fatalf("persisted fields restored host-only permission: %+v %v", injected, err)
			}
		})
	}
}
