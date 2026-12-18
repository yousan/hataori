package supervisor

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type putBackInventoryObject struct {
	info os.FileInfo
	kind string
}

func (p *putBackInventory) scan(scope string, limits putBackInventoryLimits) putBackInventoryResult {
	refused := putBackInventoryResult{Status: putBackInventoryRefused}
	incomplete := putBackInventoryResult{Status: putBackInventoryIncomplete}
	if p == nil || p.snapshots == nil || p.snapshots.state == nil || !limits.valid() || !(snapshotBinding{Scope: scope, Path: "inventory"}).valid() {
		return refused
	}
	dir, err := p.snapshots.open(false)
	if err != nil {
		return refused
	}
	defer dir.Close()
	start, err := dir.Stat()
	if err != nil {
		return refused
	}
	p.step("opened")
	names, err := dir.ReadDir(limits.Entries + 1)
	if err != nil && err != io.EOF || len(names) > limits.Entries {
		return incomplete
	}
	p.step("listed")
	objects := make(map[string]putBackInventoryObject)
	snapshots := make(map[string]snapshotRef)
	records := make(map[string]putBackRef)
	displacedDigests := make(map[string]string)
	status := putBackInventoryComplete
	remaining := limits.Bytes
	for _, entry := range names {
		name := entry.Name()
		fh, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
		if err != nil {
			status = putBackInventoryIncomplete
			continue
		}
		before, statErr := fh.Stat()
		if statErr != nil || snapshotPrivate(fh, false) != nil {
			fh.Close()
			status = putBackInventoryIncomplete
			continue
		}
		kind := ""
		switch {
		case putBackInventoryName(name, ".snapshot"):
			kind = "snapshot"
		case putBackInventoryName(name, ".put-back"):
			kind = "record"
		case putBackInventoryScratch(name, ".preparing-"), putBackInventoryScratch(name, ".put-back-preparing-"):
			kind = "scratch"
		default:
			status = putBackInventoryIncomplete
		}
		objects[name] = putBackInventoryObject{before, kind}
		if kind != "snapshot" && kind != "record" {
			fh.Close()
			continue
		}
		if before.Size() < 0 || before.Size() > snapshotMax || before.Size() > remaining {
			fh.Close()
			return incomplete
		}
		// Never read more than the explicit total byte budget, even as a file
		// grows. The post-read stamp also detects changed/truncated objects.
		limit := min(before.Size()+1, remaining)
		raw, readErr := io.ReadAll(io.LimitReader(fh, limit))
		remaining -= int64(len(raw))
		after, afterErr := fh.Stat()
		privateErr := snapshotPrivate(fh, false)
		fh.Close()
		if readErr != nil || afterErr != nil || privateErr != nil || int64(len(raw)) != before.Size() || !putBackInventorySame(before, after) {
			status = putBackInventoryIncomplete
			continue
		}
		if kind == "snapshot" {
			var envelope snapshotEnvelope
			if json.Unmarshal(raw, &envelope) != nil || !envelope.Binding.valid() || name != envelope.Binding.name() {
				status = putBackInventoryIncomplete
				continue
			}
			ref, err := snapshotVerify(raw, envelope.Binding)
			if err != nil {
				status = putBackInventoryIncomplete
				continue
			}
			snapshots[name] = ref
		} else {
			var record putBackRecord
			if json.Unmarshal(raw, &record) != nil || name != record.Binding.name() {
				status = putBackInventoryIncomplete
				continue
			}
			ref, err := verifyPutBack(raw, record.Binding)
			if err != nil {
				status = putBackInventoryIncomplete
				continue
			}
			records[name] = ref
			displacedDigests[name] = record.DisplacedDigest
		}
	}
	// Publication deliberately leaves private scratch hard links. Accept only
	// aliases accounted for inside this same directory; external or unknown
	// aliases cannot establish private, completed recovery evidence.
	for name, object := range objects {
		if object.kind == "snapshot" || object.kind == "record" {
			if !putBackInventoryLinks(name, objects) {
				delete(snapshots, name)
				delete(records, name)
				status = putBackInventoryIncomplete
			}
		} else if object.kind == "scratch" {
			matched := false
			for canonical, other := range objects {
				if (snapshots[canonical].digest != "" || records[canonical].digest != "") &&
					os.SameFile(object.info, other.info) && putBackInventoryAlias(name, other.kind) {
					matched = true
				}
			}
			if !matched {
				status = putBackInventoryIncomplete
			}
		}
	}
	var out []putBackInventoryEntry
	for name, ref := range records {
		b := ref.binding
		if b.Original.Scope != scope {
			continue
		}
		original := snapshots[b.Original.name()]
		displacedBinding := snapshotBinding{scope, b.Original.Path, b.Current}
		displaced := snapshots[displacedBinding.name()]
		if original != (snapshotRef{b.Original, b.OriginalDigest}) || displaced != (snapshotRef{displacedBinding, displacedDigests[name]}) {
			status = putBackInventoryIncomplete
			continue
		}
		out = append(out, putBackInventoryEntry{ref, original, displaced})
	}
	p.step("verified")
	// Reopening only checks the named directory's identity; all reads above
	// used the original descriptor. A swapped namespace yields no entries.
	check, err := p.snapshots.open(false)
	if err != nil {
		return refused
	}
	end, err := check.Stat()
	finalNames, listErr := check.ReadDir(limits.Entries + 1)
	check.Close()
	if listErr != nil && listErr != io.EOF || len(finalNames) != len(names) {
		return incomplete
	}
	initialNames := make(map[string]bool, len(names))
	for _, entry := range names {
		initialNames[entry.Name()] = true
	}
	for _, entry := range finalNames {
		if !initialNames[entry.Name()] {
			return incomplete
		}
	}
	if err != nil || !os.SameFile(start, end) {
		return refused
	}
	if !putBackInventorySame(start, end) || snapshotPrivate(dir, true) != nil {
		return incomplete
	}
	for name, object := range objects {
		fh, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
		if err != nil {
			return incomplete
		}
		info, err := fh.Stat()
		privateErr := snapshotPrivate(fh, false)
		fh.Close()
		if err != nil || privateErr != nil || !putBackInventorySame(object.info, info) {
			return incomplete
		}
		digest := snapshots[name].digest
		if digest == "" {
			digest = records[name].digest
		}
		if digest != "" {
			if object.info.Size() > remaining {
				return incomplete
			}
			raw, err := putBackInventoryReadObject(dir, name, object.info, &remaining)
			if err != nil || versionOf(string(raw)) != digest {
				return incomplete
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Preparation.binding.name() < out[j].Preparation.binding.name() })
	return putBackInventoryResult{status, out}
}

func putBackInventoryReadObject(dir *os.File, name string, expected os.FileInfo, remaining *int64) ([]byte, error) {
	fh, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
	if err != nil {
		return nil, errPutBackPreparation
	}
	defer fh.Close()
	before, err := fh.Stat()
	if err != nil || !putBackInventorySame(expected, before) || snapshotPrivate(fh, false) != nil {
		return nil, errPutBackPreparation
	}
	raw, err := io.ReadAll(io.LimitReader(fh, min(before.Size()+1, *remaining)))
	*remaining -= int64(len(raw))
	after, statErr := fh.Stat()
	if err != nil || statErr != nil || int64(len(raw)) != before.Size() || !putBackInventorySame(before, after) || snapshotPrivate(fh, false) != nil {
		return nil, errPutBackPreparation
	}
	return raw, nil
}

func putBackInventorySame(a, b os.FileInfo) bool {
	x, xok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return xok && yok && os.SameFile(a, b) && x.Mode == y.Mode && x.Uid == y.Uid && x.Gid == y.Gid &&
		x.Nlink == y.Nlink && x.Size == y.Size && x.Mtim == y.Mtim && x.Ctim == y.Ctim
}

func putBackInventoryName(name, suffix string) bool {
	return strings.HasSuffix(name, suffix) && heldContentHashValid(strings.TrimSuffix(name, suffix))
}

func putBackInventoryScratch(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	part := strings.TrimPrefix(name, prefix)
	raw, err := hex.DecodeString(part)
	return err == nil && len(raw) == 16 && strings.ToLower(part) == part
}

func putBackInventoryAlias(name, kind string) bool {
	return kind == "snapshot" && putBackInventoryScratch(name, ".preparing-") || kind == "record" && putBackInventoryScratch(name, ".put-back-preparing-")
}

func putBackInventoryLinks(name string, objects map[string]putBackInventoryObject) bool {
	object := objects[name]
	stat, ok := object.info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	var aliases uint64
	for alias, other := range objects {
		if os.SameFile(object.info, other.info) {
			if alias != name && !putBackInventoryAlias(alias, object.kind) {
				return false
			}
			aliases++
		}
	}
	return uint64(stat.Nlink) == aliases
}
