package main

import (
	"os"
	"testing"
)

// The capture is a container's /proc/self/mountinfo after
// mount --bind /srv/h/state/sessions/1 "/srv/h/scopes/s p" on a tmpfs.
func TestParseMountinfoSeesABindMount(t *testing.T) {
	f, err := os.Open("testdata/mountinfo-bind-under-scope.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mounts, err := parseMountinfo(f)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := mountOf(mounts, "/srv/h/scopes/s p/state.json")
	if !ok || m.point != "/srv/h/scopes/s p" || m.root != "/state/sessions/1" || m.dev == "" {
		t.Fatalf("mount %+v, %v; want the bind mount of the session's directory", m, ok)
	}
	if m, _ := mountOf(mounts, "/etc"); m.point != "/" || m.dev != "" {
		t.Fatalf("the container's overlay root %+v is proved; it can show any directory", m)
	}
	if mountsSeparate(mounts, []string{"/srv/h/scopes"}, []string{"/srv/h/state"}) {
		t.Fatal("the scopes directory holds a bind mount of the state tree, yet is separate")
	}
	if mountsSeparate(mounts, []string{"/srv/h/scopes/s p"}, []string{"/srv/h/state"}) {
		t.Fatal("the bind-mounted session directory is separate from the state tree")
	}
	if !mountsSeparate(mounts, []string{"/srv/h/scopes/t"}, []string{"/srv/h/state"}) {
		t.Fatal("a scope beside the bind mount is refused")
	}
}

func TestFileMountsListsThisProcesssMounts(t *testing.T) {
	mounts, err := fileMounts()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mountOf(mounts, t.TempDir()); !ok {
		t.Fatalf("no mount holds the test's directory in %d mounts", len(mounts))
	}
}
