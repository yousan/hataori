package supervisor

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized policy inputs, not invented chat/agent API captures.
func TestThreadListProjectionRestrictions(t *testing.T) {
	clean := threadListFacts{listProvenanceClear, listProvenanceClear, listProvenanceClear, listProvenanceClear}
	source := control.ThreadInfo{ID: 42, Kind: control.KindConversation, State: control.Asleep}
	// Seed settable strings, including nested metadata. The exact JSON key set
	// below also detects leakage of non-string source fields.
	const marker = "PRIVATE-METADATA"
	var fill func(reflect.Value)
	fill = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			v.SetString(marker)
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			fill(v.Index(0))
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Field(i).CanSet() {
					fill(v.Field(i))
				}
			}
		}
	}
	fill(reflect.ValueOf(&source).Elem())
	source.ID, source.Kind, source.State = 42, control.KindConversation, control.Asleep
	source.Name = "UNTRUSTED-CHAT-NAME"
	source.Updated = time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	before := fmt.Sprintf("%#v", source)
	for _, field := range []string{"CurrentMark", "LastTurnMark", "LookupKind", "MarkedTitle"} {
		for _, fact := range []listProvenance{listProvenanceUnknown, listProvenanceRestricted, 255} {
			t.Run(fmt.Sprintf("%s/%d", field, fact), func(t *testing.T) {
				facts := clean
				reflect.ValueOf(&facts).Elem().FieldByName(field).SetUint(uint64(fact))
				assertRestrictedThreadList(t, projectThreadList(source, facts), source.Kind, marker)
			})
		}
	}
	assertRestrictedThreadList(t, projectThreadList(source, threadListFacts{}), source.Kind, marker)
	for _, kind := range []control.ThreadKind{control.KindLookup, "", "future-kind"} {
		s := source
		s.Kind = kind
		got := projectThreadList(s, clean)
		if got.Kind != kind {
			t.Fatal("kind changed")
		}
		assertRestrictedThreadList(t, got, kind, marker)
	}
	for _, kind := range []control.ThreadKind{control.KindOrdinary, control.KindSupervisor, control.KindConversation} {
		s := source
		s.Kind = kind
		got := projectThreadList(s, clean)
		if got.Metadata == nil || got.Metadata.Title != marker ||
			got.Metadata.Last != marker || got.Metadata.Repo != marker || got.Metadata.Agent != marker || got.Metadata.Model != marker ||
			got.Metadata.Effort != marker || got.Metadata.StartedBy != source.StartedBy ||
			got.Metadata.Updated != "2026-01-02 03:04Z" || got.Number != 42 || got.State != control.Asleep || got.Kind != kind {
			t.Fatalf("clean known input lost listing facts: %+v", got)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), source.Name) {
			t.Fatal("untrusted chat name projected")
		}
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || len(entry) != 4 {
			t.Fatalf("unexpected entry fields: %s", raw)
		}
		var metadata map[string]json.RawMessage
		if json.Unmarshal(entry["metadata"], &metadata) != nil {
			t.Fatal("invalid metadata")
		}
		var keys []string
		for key := range metadata {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"agent", "effort", "last", "model", "repo", "started_by", "title", "updated"}) {
			t.Fatalf("unexpected clean metadata fields: %v", keys)
		}
		got.Metadata.Title = "changed projection"
	}
	if fmt.Sprintf("%#v", source) != before {
		t.Fatal("projection mutated input")
	}
}

func assertRestrictedThreadList(t *testing.T, got threadListEntry, kind control.ThreadKind, marker string) {
	t.Helper()
	if got.Number != 42 || got.Kind != kind || got.State != control.Asleep || got.Metadata != nil {
		t.Fatalf("restricted projection retained metadata: %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 3 || fields["number"] == nil || fields["kind"] == nil || fields["state"] == nil {
		t.Fatalf("restricted JSON is not number/kind/state only: %s", raw)
	}
	for _, text := range []string{string(raw), fmt.Sprint(got), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got)} {
		if strings.Contains(text, marker) {
			t.Fatalf("metadata leaked: %s", text)
		}
	}
}

func TestThreadListProjectionRepositoryCredentials(t *testing.T) {
	for _, address := range []string{"https://user:SECRET@example.invalid/repo", "https://user:p@ss:SECRET@example.invalid/repo", ""} {
		source := control.ThreadInfo{ID: 42, Kind: control.KindOrdinary, State: control.Asleep, Repo: address}
		facts := threadListFacts{listProvenanceClear, listProvenanceClear, listProvenanceClear, listProvenanceClear}
		got := projectThreadList(source, facts)
		if got.Metadata == nil || got.Metadata.Repo != repository(address) {
			t.Fatal("repository rendering changed")
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), "SECRET") || strings.Contains(fmt.Sprintf("%+v", got.Metadata), "SECRET") {
			t.Fatal("repository credentials exposed")
		}
	}
}
