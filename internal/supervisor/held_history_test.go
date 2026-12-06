package supervisor

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// These fixtures are normalized accepted facts, not service/agent payloads.
func historyOriginal(version string) heldOriginal {
	return heldOriginal{snapshotBinding{"scope", "notes/file", version}, versionOf("snapshot envelope identity")}
}

func historyWrite(id, expected, version string) heldHistoryEvent {
	return heldHistoryEvent{ID: id, Scope: "scope", Path: "notes/file", Kind: heldWrite, Expected: expected, Version: version, Writer: 42, Turn: 7}
}

func historyAppend(t *testing.T, h heldHistory, o heldOriginal, e heldHistoryEvent) heldHistory {
	t.Helper()
	next, err := reduceHeldHistory(h, o, e)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestHeldHistoryPreservesOriginalAndVersions(t *testing.T) {
	originalVersion, first, second := versionOf("original"), versionOf("first"), versionOf("second")
	o := historyOriginal(originalVersion)
	events := []heldHistoryEvent{
		historyWrite("one", originalVersion, first),
		historyWrite("same bytes new identity", first, first),
		historyWrite("two", first, second),
		historyWrite("original again", second, originalVersion),
	}
	events[2].Writer, events[2].Turn = 99, 8
	var h heldHistory
	for _, e := range events {
		before, _ := json.Marshal(h)
		prior := h
		h = historyAppend(t, h, o, e)
		after, _ := json.Marshal(prior)
		if !bytes.Equal(before, after) {
			t.Fatal("append changed prior history")
		}
		if h.Original != o {
			t.Fatal("first original replaced")
		}
		got, err := heldWriteVersions(h)
		if err != nil || len(got) == 0 {
			t.Fatal("lost write versions")
		}
		if len(h.Events) <= 2 && !slices.Equal(got, []string{first}) {
			t.Fatal("one exact version miscounted")
		}
	}
	if !reflect.DeepEqual(h.Events, events) {
		t.Fatal("ordered identities/attribution changed")
	}
	versions, _ := heldWriteVersions(h)
	if !slices.Equal(versions, []string{first, second, originalVersion}) {
		t.Fatal("return to original erased versions")
	}
	// A replay from before the latest current version is still identical.
	for _, e := range events {
		replay := historyAppend(t, h, o, e)
		if !reflect.DeepEqual(replay, h) {
			t.Fatal("replay was not idempotent")
		}
		replay.Events[0].ID = "caller changed result"
		if h.Events[0].ID != "one" {
			t.Fatal("replay result aliases prior slice")
		}
	}
	raw, err := marshalHeldHistory(h)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := unmarshalHeldHistory(raw)
	if err != nil || !reflect.DeepEqual(reloaded, h) {
		t.Fatal("reload lost exact history")
	}
	next := historyAppend(t, reloaded, o, historyWrite("after reload", originalVersion, first))
	if next.Original != o || len(next.Events) != len(events)+1 {
		t.Fatal("reload replaced original/history")
	}
}

func TestHeldHistoryObservationsAreRetainedFacts(t *testing.T) {
	for _, originalVersion := range []string{"", versionOf("original")} {
		o := historyOriginal(originalVersion)
		version := versionOf("recorded bytes")
		h := historyAppend(t, heldHistory{}, o, historyWrite("one", originalVersion, version))
		observations := []heldHistoryEvent{
			{ID: "shown", Scope: "scope", Path: "notes/file", Kind: heldReleaseContent, Expected: version, Version: version},
			{ID: "put back", Scope: "scope", Path: "notes/file", Kind: heldPutBack, Expected: version, Version: originalVersion},
			{ID: "missing", Scope: "scope", Path: "notes/file", Kind: heldMissing, Expected: originalVersion},
		}
		for _, event := range observations {
			h = historyAppend(t, h, o, event)
		}
		if h.Original != o || len(h.Events) != 4 || !reflect.DeepEqual(h.Events[1:], observations) {
			t.Fatal("observation erased facts")
		}
		versions, _ := heldWriteVersions(h)
		if !slices.Equal(versions, []string{version}) {
			t.Fatal("observation became a write")
		}
		raw, _ := marshalHeldHistory(h)
		reloaded, err := unmarshalHeldHistory(raw)
		if err != nil || !reflect.DeepEqual(h, reloaded) {
			t.Fatal("observation lost on reload")
		}
		h = historyAppend(t, h, o, historyWrite("after absence", "", versionOf("existing empty file")))
		if h.Original != o || len(h.Events) != 5 {
			t.Fatal("original recaptured after absence")
		}
	}
}

func TestHeldHistoryRefusesWithoutChangingPrior(t *testing.T) {
	o := historyOriginal(versionOf("original"))
	first := historyWrite("first", o.Binding.Version, versionOf("first"))
	h := historyAppend(t, heldHistory{}, o, first)
	// Give the input spare capacity: an in-place append can corrupt older values.
	h.Events = append(make([]heldHistoryEvent, 0, 20), h.Events...)
	for _, name := range []string{"scope", "path", "missing-original", "digest", "original-version", "replace-original", "expected", "replay-content", "replay-writer", "replay-turn", "replay-kind", "writer", "turn", "identity", "invalid-utf8-identity", "hash", "absent-write", "unknown-kind", "release-content", "put-back", "missing", "observation-writer", "corrupt-prior"} {
		t.Run(name, func(t *testing.T) {
			original, prior := o, heldHistory{h.Original, slices.Clone(h.Events)}
			e := historyWrite("second", first.Version, versionOf("second"))
			switch name {
			case "scope":
				e.Scope = "other"
			case "path":
				e.Path = "other"
			case "missing-original":
				original = heldOriginal{}
			case "digest":
				original.Digest = "bad"
			case "original-version":
				original.Binding.Version = "bad"
			case "replace-original":
				original.Digest = versionOf("another verified envelope")
			case "expected":
				e.Expected = o.Binding.Version
			case "replay-content":
				e = first
				e.Version = versionOf("different")
			case "replay-writer":
				e = first
				e.Writer++
			case "replay-turn":
				e = first
				e.Turn++
			case "replay-kind":
				e = first
				e.Kind = heldReleaseContent
			case "writer":
				e.Writer = 0
			case "turn":
				e.Turn = 0
			case "identity":
				e.ID = ""
			case "invalid-utf8-identity":
				e.ID = "invalid\xff"
			case "hash":
				e.Version = "not a hash"
			case "absent-write":
				e.Version = ""
			case "unknown-kind":
				e.Kind = "unknown"
			case "release-content":
				e.Kind = heldReleaseContent
				e.Writer, e.Turn = 0, 0
			case "put-back":
				e.Kind = heldPutBack
				e.Writer, e.Turn = 0, 0
			case "missing":
				e.Kind = heldMissing
				e.Writer, e.Turn = 0, 0
			case "observation-writer":
				e.Kind = heldReleaseContent
				e.Version = first.Version
			case "corrupt-prior":
				prior.Events[0].Expected = versionOf("broken original chain")
			}
			before, _ := json.Marshal(prior)
			got, err := reduceHeldHistory(prior, original, e)
			after, _ := json.Marshal(prior)
			returned, _ := json.Marshal(got)
			if err == nil || !bytes.Equal(before, after) || !bytes.Equal(before, returned) {
				t.Fatal("refusal changed or accepted history")
			}
		})
	}
	// Even a valid later binding cannot move a hold to another scope/path.
	for _, field := range []string{"scope", "path", "version"} {
		original := o
		switch field {
		case "scope":
			original.Binding.Scope = "other"
		case "path":
			original.Binding.Path = "other"
		case "version":
			original.Binding.Version = first.Version
		}
		e := historyWrite("new", first.Version, versionOf("new"))
		e.Scope, e.Path = original.Binding.Scope, original.Binding.Path
		if _, err := reduceHeldHistory(h, original, e); err == nil {
			t.Fatalf("original %s rebound", field)
		}
	}
	for _, kind := range []heldEventKind{heldReleaseContent, heldPutBack, heldMissing} {
		e := heldHistoryEvent{ID: "observation", Scope: "scope", Path: "notes/file", Kind: kind, Expected: o.Binding.Version, Version: o.Binding.Version}
		if _, err := reduceHeldHistory(heldHistory{}, o, e); err == nil {
			t.Fatal("observation established history")
		}
	}
}

func TestHeldHistoryAppendDoesNotMutateBackingStorage(t *testing.T) {
	o := historyOriginal("")
	h := historyAppend(t, heldHistory{}, o, historyWrite("first", "", versionOf("first")))
	storage := make([]heldHistoryEvent, 3)
	storage[0] = h.Events[0]
	storage[1].ID = "unrelated retained slot"
	h.Events = storage[:1]
	next := historyAppend(t, h, o, historyWrite("second", storage[0].Version, versionOf("second")))
	if len(next.Events) != 2 || storage[1].ID != "unrelated retained slot" {
		t.Fatal("append overwrote prior backing storage")
	}
	next.Events[0].ID = "caller changed result"
	if h.Events[0].ID != "first" {
		t.Fatal("append result aliases prior history")
	}
}

func TestHeldHistoryReloadRejectsCorruption(t *testing.T) {
	o := historyOriginal("")
	h := historyAppend(t, heldHistory{}, o, historyWrite("first", "", versionOf("")))
	raw, _ := marshalHeldHistory(h)
	for _, invalid := range [][]byte{append(slices.Clone(raw), []byte("{}")...), append(slices.Clone(raw), ' '), bytes.Replace(raw, []byte(`"Original":`), []byte(`"Unknown":0,"Original":`), 1), bytes.Replace(raw, []byte(`"ID":"first"`), []byte(`"ID":"duplicate","ID":"first"`), 1)} {
		if _, err := unmarshalHeldHistory(invalid); err == nil {
			t.Fatal("noncanonical history accepted")
		}
	}
	// Keep the transition valid so only the duplicate-identity guard refuses it.
	h.Events = append(h.Events, historyWrite("first", h.Events[0].Version, versionOf("second")))
	assertHeldHistoryRejected(t, h)
}

func TestHeldHistoryRequiresOriginalOnFirstWrite(t *testing.T) {
	for _, digest := range []string{"", "not a snapshot digest"} {
		o := historyOriginal("")
		o.Digest = digest
		got, err := reduceHeldHistory(heldHistory{}, o, historyWrite("first", "", versionOf("first")))
		if err == nil || !reflect.DeepEqual(got, heldHistory{}) {
			t.Fatal("first write accepted without original snapshot identity")
		}
	}
	o := historyOriginal("")
	if got, err := reduceHeldHistory(heldHistory{}, o, historyWrite("first", versionOf("unexpected existing bytes"), versionOf("first"))); err == nil || !reflect.DeepEqual(got, heldHistory{}) {
		t.Fatal("first write did not match original current version")
	}
}

func TestHeldHistoryRejectsPartialOriginal(t *testing.T) {
	o := historyOriginal("")
	h := heldHistory{Original: o}
	if _, err := reduceHeldHistory(h, o, historyWrite("first", "", versionOf("first"))); err == nil {
		t.Fatal("partial original accepted")
	}
	raw, _ := json.Marshal(h)
	if _, err := unmarshalHeldHistory(raw); err == nil {
		t.Fatal("partial original reloaded")
	}
	if _, err := marshalHeldHistory(h); err == nil {
		t.Fatal("partial original serialized")
	}
}

func TestHeldHistoryReloadedObservationReplay(t *testing.T) {
	o := historyOriginal("")
	version := versionOf("first")
	events := []heldHistoryEvent{
		historyWrite("first", "", version),
		{ID: "shown", Scope: "scope", Path: "notes/file", Kind: heldReleaseContent, Expected: version, Version: version},
		{ID: "put back", Scope: "scope", Path: "notes/file", Kind: heldPutBack, Expected: version},
		{ID: "missing", Scope: "scope", Path: "notes/file", Kind: heldMissing},
		historyWrite("later", "", versionOf("later")),
	}
	var h heldHistory
	for _, event := range events {
		h = historyAppend(t, h, o, event)
	}
	raw, _ := marshalHeldHistory(h)
	reloaded, err := unmarshalHeldHistory(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if got := historyAppend(t, reloaded, o, event); !reflect.DeepEqual(got, h) {
			t.Fatal("reloaded replay changed history")
		}
	}
	for _, event := range events[1:4] {
		event.Version = versionOf("conflicting observation")
		if _, err := reduceHeldHistory(reloaded, o, event); err == nil {
			t.Fatal("conflicting observation replay accepted")
		}
	}
}

// Exercise every boundary that consumes an already assembled history. Encoding
// with json.Marshal bypasses the validated writer, as corrupted storage can.
func assertHeldHistoryRejected(t *testing.T, h heldHistory) {
	t.Helper()
	before, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unmarshalHeldHistory(before); err == nil {
		t.Error("invalid history reloaded")
	}
	if _, err := marshalHeldHistory(h); err == nil {
		t.Error("invalid history serialized")
	}
	if _, err := heldWriteVersions(h); err == nil {
		t.Error("invalid history summarized")
	}
	e := historyWrite("valid-next", h.Events[len(h.Events)-1].Version, versionOf("next"))
	got, err := reduceHeldHistory(h, h.Original, e)
	after, _ := json.Marshal(h)
	returned, _ := json.Marshal(got)
	if err == nil || !bytes.Equal(before, after) || !bytes.Equal(before, returned) {
		t.Error("reducer accepted or changed invalid prior history")
	}
}

func TestHeldHistoryReloadRefusesObservationFirst(t *testing.T) {
	for _, kind := range []heldEventKind{heldReleaseContent, heldPutBack, heldMissing} {
		t.Run(string(kind), func(t *testing.T) {
			version := versionOf("original")
			if kind == heldMissing {
				version = ""
			}
			o := historyOriginal(version)
			e := heldHistoryEvent{ID: "observation", Scope: "scope", Path: "notes/file", Kind: kind, Expected: version, Version: version}
			assertHeldHistoryRejected(t, heldHistory{o, []heldHistoryEvent{e}})
		})
	}
}

func TestHeldHistoryRejectsNoncanonicalHashes(t *testing.T) {
	valid := versionOf("first")
	for name, bad := range map[string]string{"uppercase": strings.ToUpper(valid), "short": valid[:62]} {
		for _, field := range []string{"expected", "version", "digest"} {
			t.Run(name+"/"+field, func(t *testing.T) {
				o := historyOriginal("")
				e := historyWrite("first", "", valid)
				switch field {
				case "expected":
					e.Expected = bad
				case "version":
					e.Version = bad
				case "digest":
					o.Digest = bad
				}
				// Check shape independently of expected-current equality or
				// original rebinding, which would mask a missing hash guard.
				if heldEventShapeValid(o, e) {
					t.Error("noncanonical hash accepted as a fact")
				}
				if got, err := reduceHeldHistory(heldHistory{}, o, e); err == nil || !reflect.DeepEqual(got, heldHistory{}) {
					t.Error("noncanonical hash established history")
				}
				assertHeldHistoryRejected(t, heldHistory{o, []heldHistoryEvent{e}})
			})
		}
	}
}

func TestHeldHistoryRefusesObservationAttribution(t *testing.T) {
	o := historyOriginal(versionOf("original"))
	first := versionOf("first")
	h := historyAppend(t, heldHistory{}, o, historyWrite("first", o.Binding.Version, first))
	for _, kind := range []heldEventKind{heldReleaseContent, heldPutBack, heldMissing} {
		for _, field := range []string{"writer", "turn"} {
			t.Run(string(kind)+"/"+field, func(t *testing.T) {
				e := heldHistoryEvent{ID: "observation", Scope: "scope", Path: "notes/file", Kind: kind, Expected: first, Version: first}
				if kind == heldPutBack {
					e.Version = o.Binding.Version
				}
				if kind == heldMissing {
					e.Version = ""
				}
				if field == "writer" {
					e.Writer = 42
				} else {
					e.Turn = 7
				}
				before, _ := json.Marshal(h)
				got, err := reduceHeldHistory(h, o, e)
				after, _ := json.Marshal(h)
				returned, _ := json.Marshal(got)
				if err == nil || !bytes.Equal(before, after) || !bytes.Equal(before, returned) {
					t.Fatal("attributed observation accepted or changed prior history")
				}
				assertHeldHistoryRejected(t, heldHistory{o, append(slices.Clone(h.Events), e)})
			})
		}
	}
}

func TestHeldHistoryRefusesReleaseOfMissingContent(t *testing.T) {
	o := historyOriginal("")
	first := versionOf("first")
	h := historyAppend(t, heldHistory{}, o, historyWrite("first", "", first))
	h = historyAppend(t, h, o, heldHistoryEvent{ID: "missing", Scope: "scope", Path: "notes/file", Kind: heldMissing, Expected: first})
	e := heldHistoryEvent{ID: "release", Scope: "scope", Path: "notes/file", Kind: heldReleaseContent}
	before, _ := json.Marshal(h)
	got, err := reduceHeldHistory(h, o, e)
	after, _ := json.Marshal(h)
	returned, _ := json.Marshal(got)
	if err == nil || !bytes.Equal(before, after) || !bytes.Equal(before, returned) {
		t.Fatal("empty release observation accepted or changed prior history")
	}
	assertHeldHistoryRejected(t, heldHistory{o, append(slices.Clone(h.Events), e)})
}

func TestHeldHistoryRefusesUnboundedOrPaddedIdentity(t *testing.T) {
	for _, id := range []string{" padded", "padded ", strings.Repeat("x", 1025)} {
		o := historyOriginal("")
		e := historyWrite(id, "", versionOf("first"))
		if got, err := reduceHeldHistory(heldHistory{}, o, e); err == nil || !reflect.DeepEqual(got, heldHistory{}) {
			t.Error("invalid identity established history")
		}
		assertHeldHistoryRejected(t, heldHistory{o, []heldHistoryEvent{e}})
	}
}
