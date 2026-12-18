package workspace

import (
	"encoding/pem"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// httpsOrigin serves the repositories in the directory of x.bare over https
// with git http-backend, makes the clone's origin the address of x.bare
// there, with a user name and password and a trailing slash, and returns the
// server's base address. The clone and the check trust the server.
func httpsOrigin(t *testing.T, x *removal) string {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	srv := httptest.NewTLSServer(&cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(x.bare), "GIT_HTTP_EXPORT_ALL=1",
			"HOME=" + x.tmp, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull},
		InheritEnv: []string{"PATH"},
	})
	t.Cleanup(srv.Close)
	ca := filepath.Join(x.tmp, "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(ca, b, 0o600); err != nil {
		t.Fatal(err)
	}
	env := x.env
	x.r.Maker.Environ = func() []string { return append(env(), "GIT_SSL_CAINFO="+ca) }
	x.git(x.clone, "config", "http.sslCAInfo", ca)
	u := strings.Replace(srv.URL, "https://", "https://u:secret@", 1) + "/" + filepath.Base(x.bare) + "/"
	x.git(x.clone, "remote", "set-url", "origin", u)
	return srv.URL
}

// landed fetches every branch of origin, as a fetch with the default
// refspec does, after the branch train/x was pushed there with the commit
// id; then origin deletes the branch, as it does with one that landed, and
// so does the clone's remote-tracking ref. Only FETCH_HEAD names id then.
func landed(t *testing.T, x *removal, base, id string) {
	t.Helper()
	x.git(x.clone, "push", "-q", x.bare, id+":refs/heads/train/x")
	x.git(x.clone, "fetch", "-q", "origin")
	x.git(x.bare, "branch", "-D", "train/x")
	x.git(x.clone, "update-ref", "-d", "refs/remotes/origin/train/x")
	b, err := os.ReadFile(filepath.Join(x.clone, ".git", "FETCH_HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	// git writes the address without the user and password, the slash and
	// ".git".
	want := id + "\tnot-for-merge\tbranch 'train/x' of " + base + "/repo\n"
	if !strings.Contains(string(b), want) {
		t.Fatalf("FETCH_HEAD:\n%s\nhas no line %q", b, want)
	}
}

// A line of FETCH_HEAD fetched from the https origin records what the origin
// had: a branch it deleted since is no work of the workspace.
func TestRemoveCommitOnlyFetchHeadFromOriginNames(t *testing.T) {
	x := newRemoval(t)
	base := httpsOrigin(t, x)
	other := filepath.Join(x.tmp, "other")
	x.git(x.tmp, "clone", "-q", x.bare, other)
	x.commit(other, "n")
	x.git(x.clone, "fetch", "-q", other, "main")
	landed(t, x, base, x.git(x.clone, "rev-parse", "FETCH_HEAD"))
	os.RemoveAll(other)
	if err := x.check(); err != nil {
		t.Fatalf("check: %v", err)
	}
}

// A line fetched over https from a repository that is no configured remote
// is checked.
func TestRefuseCommitOnlyFetchHeadFromAnotherURLNames(t *testing.T) {
	x := newRemoval(t)
	base := httpsOrigin(t, x)
	gone := x.bareWithCommit("gone")
	x.git(x.clone, "fetch", "-q", base+"/gone.git", "main")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, x.check(), OtherRef, "")
}

// A line from the origin that names an annotated tag is checked: the origin
// may have deleted the tag, and the commit it names is on main.
func TestRefuseTagOnlyFetchHeadFromOriginNames(t *testing.T) {
	x := newRemoval(t)
	base := httpsOrigin(t, x)
	x.git(x.clone, "tag", "-a", "-m", "t", "t")
	x.git(x.clone, "push", "-q", x.bare, "refs/tags/t")
	x.git(x.clone, "tag", "-d", "t")
	x.git(x.clone, "fetch", "-q", "--no-tags", "origin", "tag", "t")
	tag := x.git(x.clone, "rev-parse", "refs/tags/t")
	x.git(x.clone, "tag", "-d", "t")
	x.git(x.bare, "tag", "-d", "t")
	b, err := os.ReadFile(filepath.Join(x.clone, ".git", "FETCH_HEAD"))
	if want := tag + "\t\ttag 't' of " + base + "/repo\n"; err != nil || string(b) != want {
		t.Fatalf("FETCH_HEAD %q, %v; want %q", b, err, want)
	}
	wantRefusal(t, x.check(), OtherObject, "")
}

// A commit that such a line names is still refused when the workspace names
// it otherwise, for the reason it has without the line.
func TestRefuseCommitFetchHeadFromOriginAndElsewhereNames(t *testing.T) {
	for name, tc := range map[string]struct {
		make   func(x *removal) string
		reason Reason
	}{
		"a local branch": {func(x *removal) string {
			x.git(x.clone, "checkout", "-q", "-b", "w")
			x.commit(x.clone, "w")
			id := x.git(x.clone, "rev-parse", "HEAD")
			x.git(x.clone, "checkout", "-q", "main")
			return id
		}, UnpushedRef},
		"the stash": {func(x *removal) string {
			x.write("a", "changed\n")
			x.git(x.clone, "stash", "-q")
			return x.git(x.clone, "rev-parse", "refs/stash")
		}, Stash},
		"a reflog": {func(x *removal) string {
			x.git(x.clone, "checkout", "-q", "-b", "w")
			x.commit(x.clone, "w")
			id := x.git(x.clone, "rev-parse", "HEAD")
			x.git(x.clone, "checkout", "-q", "main")
			x.git(x.clone, "branch", "-q", "-D", "w") // HEAD's reflog keeps it
			return id
		}, ReflogOnly},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			base := httpsOrigin(t, x)
			landed(t, x, base, tc.make(x))
			wantRefusal(t, x.check(), tc.reason, "")
		})
	}
}

func TestFetchHeadSource(t *testing.T) {
	for u, want := range map[string]string{
		"https://u:p@host/o/r.git/":   "https://host/o/r",
		"https://host/o/r":            "https://host/o/r",
		"https://host/o/r.git.git":    "https://host/o/r.git",
		"https://host/a@b/r":          "https://host/a@b/r",
		"ssh://git@host:22/o/r.git":   "ssh://host:22/o/r",
		"git@host:o/r.git":            "host:o/r",
		"host:o/r":                    "host:o/r",
		"https://host/.git":           "https://host/",
		"https://host/x.git":          "https://host/x",
		"https://host/o/r\n.git":      `https://host/o/r\n`,
		"ftp+x-1.y://u@host/o/r.git/": "ftp+x-1.y://host/o/r",
		"a_b://u@host/r":              "a_b://u@host/r",
	} {
		if got := fetchHeadSource(u); got != want {
			t.Errorf("fetchHeadSource(%q) = %q, want %q", u, got, want)
		}
	}
}
