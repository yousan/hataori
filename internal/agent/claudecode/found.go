package claudecode

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/yousan/hataori/internal/agent"
)

// Since 2.1.353 the folder-trust dialog names no files (#3023, #3037,
// testdata/2.1.354/trust_*): it asks to trust the folder and says only that
// files there can run code. Trusting it still loads the project's settings
// and their hooks, as it did. So the launch looks for itself, on the machine
// that holds the workspace, for what the dialog used to name (findLoads), and
// the codec answers that dialog by what the launch found (Spec.Found).

// directoryHooks are the directories whose files may declare hooks: in their
// front matter, skills and agents since 2.1.341 (#2284), commands since
// 2.1.348.
var directoryHooks = []string{".claude/skills", ".claude/agents", ".claude/commands"}

// What findLoads reads of a directory of hooks, at most: past either bound it
// cannot tell, and counts the directory as one that declares hooks.
const (
	maxHookEntries  = 2000
	maxHookFileSize = 1 << 20
)

// errCannotTell stops a walk that cannot tell whether a directory declares
// hooks.
var errCannotTell = errors.New("cannot tell")

// findLoads returns what trusting the workspace dir would load, as the
// dialogs up to 2.1.352 named it: the project's settings files and .mcp.json,
// here or in a folder above, when they exist; and each of directoryHooks that
// declares hooks. Whatever it cannot check is in it too. It returns nil when
// dir is not an absolute path: then it did not look.
func findLoads(dir string) *agent.Found {
	if !filepath.IsAbs(dir) {
		return nil
	}
	found := &agent.Found{}
	for _, name := range settingsFiles {
		if mayExist(filepath.Join(dir, filepath.FromSlash(name))) {
			found.Loads = append(found.Loads, name)
		}
	}
	for d := filepath.Clean(dir); ; {
		if mayExist(filepath.Join(d, ".mcp.json")) {
			found.Loads = append(found.Loads, ".mcp.json")
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	for _, name := range directoryHooks {
		if mayDeclareHooks(filepath.Join(dir, filepath.FromSlash(name))) {
			found.Loads = append(found.Loads, name)
		}
	}
	return found
}

// mayExist reports whether path exists, of any kind, or cannot be told not
// to.
func mayExist(path string) bool {
	_, err := os.Lstat(path)
	return !absent(err)
}

// absent reports whether err says that a path does not exist: it, or a
// folder on its way.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// mayDeclareHooks reports whether a file under the directory root may declare
// hooks: whether one mentions hooks anywhere, in any case, or holds an escape
// in its front matter, which could spell the word otherwise. A directory that
// is a link or no directory, an entry that is no regular file, and anything it
// cannot read or that is past its bounds count as declaring hooks. It looks
// at no more than it must: a false yes blocks a start, which a person can let
// through; a false no would let a repository's hooks run.
func mayDeclareHooks(root string) bool {
	info, err := os.Lstat(root)
	if absent(err) {
		return false
	}
	if err != nil || !info.IsDir() {
		return true
	}
	entries := 0
	declares := false
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entries++; entries > maxHookEntries {
			return errCannotTell
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errCannotTell
		}
		b, err := readAtMost(path, maxHookFileSize)
		if err != nil {
			return err
		}
		if fileMayDeclareHooks(b) {
			declares = true
			return fs.SkipAll
		}
		return nil
	})
	return declares || err != nil
}

// fileMayDeclareHooks reports whether a file of a directory of hooks may
// declare them: whether it mentions hooks, in any case, or its front matter,
// up to the second line of three dashes, or all of it without one, holds a
// backslash.
func fileMayDeclareHooks(b []byte) bool {
	if bytes.Contains(bytes.ToLower(b), []byte("hooks")) {
		return true
	}
	front := b
	if _, rest, found := bytes.Cut(b, []byte("---")); found {
		if i := frontMatterEnd(rest); i >= 0 {
			front = b[:len(b)-len(rest)+i]
		}
	}
	return bytes.ContainsRune(front, '\\')
}

// frontMatterEnd returns where the line that ends front matter starts in
// b, the text after its first line of dashes, or -1 without one: a later
// line of three dashes and nothing but spaces or tabs after them. A line
// that only starts with them, such as "---padding: x", is front matter.
func frontMatterEnd(b []byte) int {
	for at := 0; ; {
		i := bytes.Index(b[at:], []byte("\n---"))
		if i < 0 {
			return -1
		}
		start := at + i + 1
		line := b[start+3:]
		if j := bytes.IndexByte(line, '\n'); j >= 0 {
			line = line[:j]
		}
		if len(bytes.Trim(line, " \t\r")) == 0 {
			return start
		}
		at = start
	}
}

// readAtMost reads the file at path, and fails when it holds more than max
// bytes.
func readAtMost(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errCannotTell
	}
	return b, nil
}
