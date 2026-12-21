package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/runner"
)

// kernelName is the last spelling dirIdentity gives p: the kernel's.
func kernelName(t *testing.T, p string) string {
	t.Helper()
	id, names := dirIdentity(p)
	if id.Observation != chat.FileRootVerified {
		t.Fatalf("%s is not proved", p)
	}
	return names[len(names)-1]
}

// A bind mount shows a directory with the lineage of where it is mounted,
// so only the mount table tells that the thread's directory shows a
// private one.
func TestConfinedFileRootsRefuseAPrivateDirectoryThroughAMount(t *testing.T) {
	f := newFileRootsFixture(t)
	scope := kernelName(t, f.scope)
	session := kernelName(t, runner.StateDir(f.root, 1))
	attachments := kernelName(t, filepath.Join(runner.StateDir(f.root, 1), "attachments"))
	disk := fileMount{dev: "8:1", root: "/", point: "/"}
	for name, c := range map[string]struct {
		mounts []fileMount
		err    error
		allow  bool
	}{
		"no mount aliases":                        {mounts: []fileMount{disk}, allow: true},
		"another disk mounted elsewhere":          {mounts: []fileMount{disk, {dev: "8:2", root: "/", point: filepath.Join(f.root, "elsewhere")}}, allow: true},
		"the session's directory below the scope": {mounts: []fileMount{disk, {dev: "8:1", root: session, point: filepath.Join(scope, "x")}}},
		"the attachments below the scope":         {mounts: []fileMount{disk, {dev: "8:1", root: attachments, point: filepath.Join(scope, "x")}}},
		"an unrelated disk below the scope":       {mounts: []fileMount{disk, {dev: "8:2", root: "/", point: filepath.Join(scope, "x")}}},
		"the scope is the session's directory":    {mounts: []fileMount{disk, {dev: "8:1", root: session, point: scope}}},
		"the scope is inside the session's":       {mounts: []fileMount{disk, {dev: "8:1", root: filepath.Join(session, "y"), point: scope}}},
		"the scope below the session's directory": {mounts: []fileMount{disk, {dev: "8:1", root: scope, point: filepath.Join(session, "y")}}},
		"the scope on a filesystem not proved":    {mounts: []fileMount{disk, {dev: "", root: "/", point: scope}}},
		"the mounts cannot be listed":             {err: errors.New("no mounts")},
		"no mounts listed":                        {},
	} {
		t.Run(name, func(t *testing.T) {
			old := listMounts
			listMounts = func() ([]fileMount, error) { return c.mounts, c.err }
			t.Cleanup(func() { listMounts = old })
			roots, err := f.roots(t.Context(), 1, 1)
			if c.allow {
				if err != nil || len(roots) != 1 {
					t.Fatalf("roots %v, %v; want the scope's directory", roots, err)
				}
				return
			}
			if !errors.Is(err, chat.ErrConfinedFileRoots) || roots != nil {
				t.Fatalf("roots %v, %v; want a refusal", roots, err)
			}
		})
	}
}

func TestMountsSeparateComparesFilesystemPaths(t *testing.T) {
	mounts := []fileMount{
		{dev: "8:1", root: "/", point: "/"},
		{dev: "8:2", root: "/", point: "/data"},
		{dev: "8:2", root: "/inst/state", point: "/srv/state"},
	}
	for _, c := range []struct {
		publish, private string
		want             bool
	}{
		{"/data/inst/scopes/s", "/data/inst/state", true},
		{"/data/inst/state/sessions/1", "/data/inst/state", false},
		{"/srv/state/sessions/1", "/data/inst/state", false}, // the same directory through the bind mount
		{"/data/inst", "/srv/state", false},                  // holds the state tree's directory
		{"/srv", "/home/inst/state", false},                  // a mount below publish
		{"/home/inst/scopes/s", "/data/inst/state", true},    // another disk
		{"/home/inst/scopes/s", "/home/inst/scopes-state", true},
	} {
		if got := mountsSeparate(mounts, []string{c.publish}, []string{c.private}); got != c.want {
			t.Errorf("mountsSeparate(%s, %s) = %v, want %v", c.publish, c.private, got, c.want)
		}
	}
}
