package supervisor

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

const errHeldHistory = refusal("the held content history cannot be verified")

// heldOriginal is a serializable snapshot identity, not proof of its storage.
// The future caller must verify the snapshotRef with fileSnapshots.read and
// authorize scope/path before reducing trusted, accepted facts. No file, DB,
// approval, scope policy or mark operation is performed by this helper.
type heldOriginal struct {
	Binding snapshotBinding
	Digest  string
}

func (o heldOriginal) valid() bool {
	return o.Binding.valid() && heldHash(o.Digest, false)
}

func heldHash(version string, absent bool) bool {
	if version == "" {
		return absent
	}
	raw, err := hex.DecodeString(version)
	return err == nil && len(raw) == 32 && strings.ToLower(version) == version
}

type heldEventKind string

const (
	heldWrite          heldEventKind = "write"
	heldReleaseContent heldEventKind = "release-content"
	heldPutBack        heldEventKind = "put-back"
	heldMissing        heldEventKind = "missing"
)

// Every identity is stable within this history, including observations.
// Expected is the preceding recorded current version, not an on-disk check.
// Empty versions mean absence, distinct from an existing empty file's hash.
// ReleaseContent means only that exact content was observed for a request;
// neither it nor any other event grants release/restore or clears provenance.
type heldHistoryEvent struct {
	ID       string
	Scope    string
	Path     string
	Kind     heldEventKind
	Expected string
	Version  string
	Writer   control.ThreadID
	Turn     int64
}

type heldHistory struct {
	Original heldOriginal
	Events   []heldHistoryEvent
}

// reduceHeldHistory preserves the first original binding and every accepted
// event in order. Refusal returns the prior value without changing its backing
// slice. Replay is checked before current-version comparison: an identical old
// event remains idempotent after later writes.
func reduceHeldHistory(prior heldHistory, original heldOriginal, event heldHistoryEvent) (heldHistory, error) {
	if !validHeldHistory(prior) {
		return prior, errHeldHistory
	}
	return appendHeldEvent(prior, original, event)
}

func appendHeldEvent(prior heldHistory, original heldOriginal, event heldHistoryEvent) (heldHistory, error) {
	if !heldEventShapeValid(original, event) {
		return prior, errHeldHistory
	}
	if prior.Original != (heldOriginal{}) && prior.Original != original {
		return prior, errHeldHistory
	}
	for _, old := range prior.Events {
		if old.ID == event.ID {
			if old != event {
				return prior, errHeldHistory
			}
			return heldHistory{prior.Original, slices.Clone(prior.Events)}, nil
		}
	}
	current := original.Binding.Version
	if len(prior.Events) != 0 {
		current = prior.Events[len(prior.Events)-1].Version
	} else if event.Kind != heldWrite {
		return prior, errHeldHistory
	}
	if !heldTransitionValid(original, current, event) {
		return prior, errHeldHistory
	}
	out := heldHistory{original, slices.Clone(prior.Events)}
	out.Events = append(out.Events, event)
	return out, nil
}

func heldEventShapeValid(original heldOriginal, event heldHistoryEvent) bool {
	if !original.valid() || event.Scope != original.Binding.Scope || event.Path != original.Binding.Path ||
		event.ID == "" || !utf8.ValidString(event.ID) || strings.TrimSpace(event.ID) != event.ID || len(event.ID) > 1024 ||
		!heldHash(event.Expected, true) || !heldHash(event.Version, true) {
		return false
	}
	return true
}

func heldTransitionValid(original heldOriginal, current string, event heldHistoryEvent) bool {
	if event.Expected != current {
		return false
	}
	switch event.Kind {
	case heldWrite:
		if event.Version == "" || event.Writer <= 0 || event.Turn <= 0 {
			return false
		}
	case heldReleaseContent:
		if event.Version == "" || event.Version != current || event.Writer != 0 || event.Turn != 0 {
			return false
		}
	case heldPutBack:
		if event.Version != original.Binding.Version || event.Writer != 0 || event.Turn != 0 {
			return false
		}
	case heldMissing:
		if event.Version != "" || event.Writer != 0 || event.Turn != 0 {
			return false
		}
	default:
		return false
	}
	return true
}

// Revalidate the chain in one pass on reload and before another event.
// Validation never rebuilds/clones each prefix; the returned immutable history
// is copied only once when an event is accepted. An empty
// history is only the zero value; a binding without its first write is partial.
func validHeldHistory(h heldHistory) bool {
	if len(h.Events) == 0 {
		return h.Original == (heldOriginal{})
	}
	if !h.Original.valid() {
		return false
	}
	seen := make(map[string]bool, len(h.Events))
	current := h.Original.Binding.Version
	for i, event := range h.Events {
		if seen[event.ID] || !heldEventShapeValid(h.Original, event) || i == 0 && event.Kind != heldWrite ||
			!heldTransitionValid(h.Original, current, event) {
			return false
		}
		seen[event.ID] = true
		current = event.Version
	}
	return true
}

// heldWriteVersions retains first-seen order of distinct accepted content
// hashes. Two identities writing the same hash are one exact version; returning
// to original bytes after another hash remains multiple versions. Observations
// and the original snapshot are not accepted write identities.
func heldWriteVersions(h heldHistory) ([]string, error) {
	if !validHeldHistory(h) {
		return nil, errHeldHistory
	}
	var versions []string
	seen := make(map[string]bool)
	for _, event := range h.Events {
		if event.Kind == heldWrite && !seen[event.Version] {
			versions = append(versions, event.Version)
			seen[event.Version] = true
		}
	}
	return versions, nil
}

// This encoding is helper-private data, not a public protocol or durable store.
// Canonical readback rejects duplicate/unknown fields and trailing values;
// storage authenticity and publication remain the integrating caller's job.
func marshalHeldHistory(h heldHistory) ([]byte, error) {
	if !validHeldHistory(h) {
		return nil, errHeldHistory
	}
	return json.Marshal(h)
}

func unmarshalHeldHistory(raw []byte) (heldHistory, error) {
	var h heldHistory
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || !validHeldHistory(h) {
		return heldHistory{}, errHeldHistory
	}
	canonical, err := json.Marshal(h)
	if err != nil || !bytes.Equal(raw, canonical) {
		return heldHistory{}, errHeldHistory
	}
	return h, nil
}
