package chat

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized-policy fixtures, not filesystem/provider captures. The
// strings are opaque directory IDs; a shared textual prefix proves no ancestry.
func verifiedFileRoot(ids ...string) FileRootIdentity {
	return FileRootIdentity{Lineage: ids, Observation: FileRootVerified}
}

func privateFileRoots() ConfinedPrivateFileRoots {
	return ConfinedPrivateFileRoots{
		Attachments: []FileRootIdentity{verifiedFileRoot("fs", "state", "attachments")},
		State:       []FileRootIdentity{verifiedFileRoot("fs", "state")},
	}
}

func publishFileRoot(ids ...string) ConfinedFileRoot {
	return ConfinedFileRoot{Identity: verifiedFileRoot(ids...), Purpose: ConfinedFileRootPublish}
}

func TestConfinedFileRootsSelectOnlyExplicitPublication(t *testing.T) {
	roots := []ConfinedFileRoot{
		{Identity: verifiedFileRoot("fs", "read"), Purpose: ConfinedFileRootRead},
		publishFileRoot("fs", "workspace"),
		{Identity: verifiedFileRoot("fs", "state", "attachments"), Purpose: ConfinedFileRootRead},
		publishFileRoot("other-fs", "export"),
		publishFileRoot("fs", "workspace"),            // a verified alias coalesces
		publishFileRoot("fs", "workspace", "results"), // known public overlap
	}
	want := []string{"workspace", "export", "results"}
	got, err := PlanConfinedFileRoots(roots, privateFileRoots())
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
	got[0] = "changed-result"
	if roots[1].Identity.Lineage[1] != "workspace" {
		t.Fatal("result aliases input")
	}
	for _, candidates := range [][]ConfinedFileRoot{nil, roots[:1]} {
		got, err := PlanConfinedFileRoots(candidates, privateFileRoots())
		if err != nil || len(got) != 0 {
			t.Fatalf("no publication permission: got %v, %v", got, err)
		}
	}
}

func TestConfinedFileRootsContainmentBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		root ConfinedFileRoot
		deny bool
	}{
		{"separate", publishFileRoot("fs", "workspace"), false},
		{"sibling-prefix", publishFileRoot("fs", "state-public"), false},
		{"longer-sibling-prefix", publishFileRoot("fs", "attachments-public"), false},
		{"parent-of-state", publishFileRoot("fs"), true},
		{"state-relabelled", publishFileRoot("fs", "state"), true},
		{"state-descendant", publishFileRoot("fs", "state", "report"), true},
		{"attachment-relabelled", publishFileRoot("fs", "state", "attachments"), true},
		{"attachment-descendant", publishFileRoot("fs", "state", "attachments", "image"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A safe candidate first must not escape as a partial result.
			roots := []ConfinedFileRoot{publishFileRoot("fs", "safe"), tc.root}
			got, err := PlanConfinedFileRoots(roots, privateFileRoots())
			if tc.deny {
				assertConfinedRootsRefused(t, got, err)
			} else if err != nil || len(got) != 2 {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
	// Attachments need their own exclusion even when outside the state tree.
	private := privateFileRoots()
	private.Attachments = []FileRootIdentity{verifiedFileRoot("fs", "inputs", "private")}
	for _, root := range []ConfinedFileRoot{
		publishFileRoot("fs", "inputs"),
		publishFileRoot("fs", "inputs", "private"),
		publishFileRoot("fs", "inputs", "private", "image"),
	} {
		got, err := PlanConfinedFileRoots([]ConfinedFileRoot{root}, private)
		assertConfinedRootsRefused(t, got, err)
	}
}

func assertConfinedRootsRefused(t *testing.T, got []string, err error) {
	t.Helper()
	if got != nil || err != ErrConfinedFileRoots {
		t.Fatalf("refusal must return no identities and only the fixed error: %v, %v", got, err)
	}
	if err.Error() != "confined file roots cannot be verified for publication" {
		t.Fatal("refusal disclosed supplied data")
	}
}

func TestConfinedFileRootsUnknownAndInconsistentFactsRefuse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*[]ConfinedFileRoot, *ConfinedPrivateFileRoots)
	}{
		{"missing-attachments", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) { p.Attachments = nil }},
		{"missing-state", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) { p.State = nil }},
		{"unknown-candidate", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			(*r)[0].Identity.Observation = FileRootUnknown
		}},
		{"unknown-attachments", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) {
			p.Attachments[0].Observation = FileRootUnknown
		}},
		{"unknown-state", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) { p.State[0].Observation = FileRootUnknown }},
		{"ambiguous-alias", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			(*r)[0].Identity.Observation = FileRootAmbiguous
		}},
		{"unsupported-proof", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) { (*r)[0].Identity.Observation = 255 }},
		{"missing-lineage", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) { (*r)[0].Identity.Lineage = nil }},
		{"missing-ancestor-id", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) { (*r)[0].Identity.Lineage[0] = "" }},
		{"missing-leaf-id", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) { (*r)[0].Identity.Lineage[1] = "" }},
		{"unspecified-purpose", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			(*r)[0].Purpose = ConfinedFileRootUnspecified
		}},
		{"unsupported-purpose", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) { (*r)[0].Purpose = 255 }},
		{"unknown-read-root", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			*r = append(*r, ConfinedFileRoot{Purpose: ConfinedFileRootRead})
		}},
		{"alias-with-other-parent", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			*r = append(*r, publishFileRoot("fs", "workspace", "state"))
		}},
		{"truncated-ancestry", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			*r = append(*r, publishFileRoot("state"))
		}},
		{"cycle", func(r *[]ConfinedFileRoot, _ *ConfinedPrivateFileRoots) {
			*r = append(*r, publishFileRoot("fs", "workspace", "fs"))
		}},
		{"conflicting-exclusions", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) {
			p.Attachments = append(p.Attachments, verifiedFileRoot("other-fs", "state"))
		}},
		{"additional-unknown-exclusion", func(_ *[]ConfinedFileRoot, p *ConfinedPrivateFileRoots) {
			p.State = append(p.State, FileRootIdentity{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roots := []ConfinedFileRoot{publishFileRoot("fs", "workspace")}
			private := privateFileRoots()
			tc.change(&roots, &private)
			got, err := PlanConfinedFileRoots(roots, private)
			assertConfinedRootsRefused(t, got, err)
		})
	}
}

func TestConfinedFileRootsPrivateAliasesCannotAcquirePurpose(t *testing.T) {
	for _, identity := range []FileRootIdentity{
		verifiedFileRoot("fs", "state"),
		verifiedFileRoot("fs", "state", "attachments"),
	} {
		for _, publishFirst := range []bool{false, true} {
			roots := []ConfinedFileRoot{
				{Identity: identity, Purpose: ConfinedFileRootRead},
				{Identity: identity, Purpose: ConfinedFileRootPublish},
			}
			if publishFirst {
				slices.Reverse(roots)
			}
			before := slices.Clone(identity.Lineage)
			got, err := PlanConfinedFileRoots(roots, privateFileRoots())
			assertConfinedRootsRefused(t, got, err)
			if !reflect.DeepEqual(before, identity.Lineage) {
				t.Fatal("planner changed its input")
			}
		}
	}
}

// This exercises the existing ordinary-worker path outside the planner. It
// supplies no confined observations/exclusions, and retains state/attachment
// publication under its existing FileRoots callback. All files are disposable.
func TestOrdinaryFileRootsBypassConfinedPlanner(t *testing.T) {
	_, state, _, opt := withDirs(t)
	f := newFront(t, workspaces{}, opt)
	id, _ := f.started(t)
	attachments := filepath.Join(state, "attachments")
	if err := os.Mkdir(attachments, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := []string{write(t, filepath.Join(state, "result.txt"), 3), write(t, filepath.Join(attachments, "image.txt"), 4)}
	rows := f.fe.fileRows(context.Background(), control.Event{Thread: id, Pos: 123}, f.conv(id), 1, paths, "")
	if len(rows) != 1 || len(rows[0].Message.Files) != 2 {
		t.Fatalf("ordinary worker's existing roots changed: %+v", rows)
	}
	for i, file := range rows[0].Message.Files {
		b, err := os.ReadFile(file.Path)
		if err != nil || len(b) != i+3 {
			t.Fatalf("ordinary file %d: length %d, error %v", i, len(b), err)
		}
	}
}
