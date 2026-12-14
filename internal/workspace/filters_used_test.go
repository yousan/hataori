package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// globalFilter writes a global configuration that defines the filter driver
// the way `git lfs install` does, with commands that make the file it
// returns, and gives State that configuration.
func (f *repoFixture) globalFilter(driver string) (ran string, state func() (control.WorkspaceState, error)) {
	f.t.Helper()
	ran = filepath.Join(f.home, "global-filter-ran")
	global := filepath.Join(f.home, "gitconfig")
	f.git(f.home, "config", "--file", global, "filter."+driver+".clean", "touch "+ran+"; cat")
	f.git(f.home, "config", "--file", global, "filter."+driver+".smudge", "touch "+ran+"; cat")
	f.git(f.home, "config", "--file", global, "filter."+driver+".process", "touch "+ran+"; exit 1")
	f.git(f.home, "config", "--file", global, "filter."+driver+".required", "true")
	return ran, func() (control.WorkspaceState, error) {
		return Maker{Environ: func() []string {
			return append(f.env(), "GIT_CONFIG_GLOBAL="+global)
		}}.State(context.Background(), f.clone)
	}
}

// A driver that is configured but that no counted file uses changes no
// count, so the counts carry no qualification.
func TestStateWithAFilterThatNoFileUses(t *testing.T) {
	for name, set := range map[string]func(f *repoFixture){
		"clean clone": func(f *repoFixture) {},
		"changed and untracked files": func(f *repoFixture) {
			f.write("a", "one\nTWO\nthree\n")
			f.write("b", "new\n")
		},
		"attribute for files that are not there": func(f *repoFixture) {
			f.write("a", "one\nTWO\nthree\n")
			os.WriteFile(filepath.Join(f.clone, ".git", "info", "attributes"), []byte("*.bin filter=lfs\n"), 0o600)
		},
		"attribute naming a driver that is not configured": func(f *repoFixture) {
			f.write("a", "one\nTWO\nthree\n")
			os.WriteFile(filepath.Join(f.clone, ".git", "info", "attributes"), []byte("* filter=other\n"), 0o600)
		},
		"submodule": func(f *repoFixture) {
			sub := f.addSubmodule(f.clone, "sub")
			os.WriteFile(filepath.Join(sub, "s"), []byte("t\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepo(t)
			set(f)
			ran, state := f.globalFilter("lfs")
			st, err := state()
			if err != nil {
				t.Fatal(err)
			}
			if st.FiltersDisabled {
				t.Errorf("filters_disabled set, though no file uses the driver: %+v", st)
			}
			if _, err := os.Lstat(ran); !os.IsNotExist(err) {
				t.Fatalf("State ran the filter, or marker unreadable: %v", err)
			}
		})
	}
}

// git check-attr says "unspecified" both for a file with no filter
// attribute and for one whose filter is named "unspecified".
func TestStateWithAFilterNamedUnspecified(t *testing.T) {
	for name, attributes := range map[string]string{
		"no file uses it": "",
		"a file uses it":  "a filter=unspecified\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepo(t)
			f.write("a", "one\nTWO\nthree\n")
			os.WriteFile(filepath.Join(f.clone, ".git", "info", "attributes"), []byte(attributes), 0o600)
			ran, state := f.globalFilter("unspecified")
			st, err := state()
			if err != nil {
				t.Fatal(err)
			}
			if st.FiltersDisabled != (attributes != "") {
				t.Errorf("filters_disabled is %v: %+v", st.FiltersDisabled, st)
			}
			if _, err := os.Lstat(ran); !os.IsNotExist(err) {
				t.Fatalf("State ran the filter, or marker unreadable: %v", err)
			}
		})
	}
}

// A file under a configured driver still qualifies the counts, whichever
// repository configures the driver and whether the file is tracked or not.
func TestStateWithAFileUnderAFilter(t *testing.T) {
	for name, set := range map[string]func(f *repoFixture){
		"tracked file, global driver": func(f *repoFixture) {
			os.WriteFile(filepath.Join(f.clone, ".git", "info", "attributes"), []byte("a filter=lfs\n"), 0o600)
		},
		"untracked file, global driver": func(f *repoFixture) {
			os.WriteFile(filepath.Join(f.clone, ".git", "info", "attributes"), []byte("*.bin filter=lfs\n"), 0o600)
			f.write("b.bin", "new\n")
		},
		"submodule file, global driver": func(f *repoFixture) {
			sub := f.addSubmodule(f.clone, "sub")
			attributes := f.git(sub, "rev-parse", "--path-format=absolute", "--git-path", "info/attributes")
			os.MkdirAll(filepath.Dir(attributes), 0o700)
			os.WriteFile(attributes, []byte("s filter=lfs\n"), 0o600)
		},
		"committed attributes, global driver": func(f *repoFixture) {
			f.write(".gitattributes", "a filter=lfs\n")
			f.git(f.clone, "add", ".gitattributes")
			f.git(f.clone, "commit", "-q", "-m", "attributes")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepo(t)
			set(f)
			ran, state := f.globalFilter("lfs")
			st, err := state()
			if err != nil {
				t.Fatal(err)
			}
			if !st.FiltersDisabled {
				t.Errorf("filters_disabled not set, though a file uses the driver: %+v", st)
			}
			if _, err := os.Lstat(ran); !os.IsNotExist(err) {
				t.Fatalf("State ran the filter, or marker unreadable: %v", err)
			}
		})
	}
}
