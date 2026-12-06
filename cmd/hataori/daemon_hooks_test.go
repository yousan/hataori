package main

import "testing"

// hooksAt gives the hooks of the instance at root, for the test to set
// before or while its daemon runs, and drops them when the test ends.
func hooksAt(t testing.TB, root string) *daemonHooks {
	t.Helper()
	k := hooksKey(root)
	h, loaded := rootHooks.LoadOrStore(k, &daemonHooks{})
	if !loaded {
		t.Cleanup(func() { rootHooks.Delete(k) })
	}
	return h.(*daemonHooks)
}

// A hook set for the instance at one root is not seen by an instance at
// another, so that tests of different roots run at the same time.
func TestHooksAreTheirRootsOnly(t *testing.T) {
	t.Parallel()
	a, b := t.TempDir(), t.TempDir()
	hooksAt(t, a).tmuxProgram = func() string { return "a" }
	if hooksFor(b).tmuxProgram != nil {
		t.Fatal("the hook of one root is seen at another")
	}
	if f := hooksFor(a + "/."); f.tmuxProgram == nil || f.tmuxProgram() != "a" {
		t.Fatal("the hook is not seen at its own root, spelled another way")
	}
}
