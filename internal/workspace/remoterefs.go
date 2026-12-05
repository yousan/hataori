package workspace

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Bound both enumeration and recursion independently of the object proof.
// Exceeding either bound refuses proof rather than trusting unexamined refs.
const remoteRefEntryLimit = 1 << 20
const remoteRefDepthLimit = 128

// remoteReferences checks the storage that retains advertised remote tips.
// Independent objects alone are insufficient: a ref that disappears with a
// workspace can leave those objects unreachable and eligible for collection.
// Both files-backend refs/packed-refs and reftable storage must be independent;
// the latter includes tables.list and every table file below reftable/.
// gitReads includes common directories; walk checks every intermediate link,
// including a path through a root that ultimately leads back outside it.
func (c *checker) remoteReferences(reads []string) (Reason, error) {
	budget := remoteRefEntryLimit
	seen := map[string]bool{}
	for _, r := range reads {
		fi, err := os.Stat(r)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			continue // A bundle or gitfile has no refs directory of its own.
		}
		if repository, err := gitMayTake(r); err != nil {
			return "", err
		} else if !repository {
			continue
		}
		for _, name := range []string{"refs", "packed-refs", "reftable"} {
			p := filepath.Join(r, name)
			// Only a genuinely absent entry is optional. A dangling symlink,
			// unreadable entry or disappearing child cannot establish proof.
			if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return "", err
			}
			if reason, err := c.remoteReferencePath(p, name != "packed-refs", 0, &budget, seen); err != nil || reason != "" {
				return reason, err
			}
		}
	}
	return "", nil
}

// gitMayTake reports whether git could take the directory r as a repository.
// gitReads also lists a non-bare remote's working tree, where refs or reftable
// are only project files. Git takes a directory as a repository only when it
// has HEAD, and objects and refs in its common directory (is_git_directory).
// A linked worktree's common directory is in the reads on its own, so only
// HEAD is required of one with a commondir file. Every entry that exists in
// any form counts, so a dangling or unreadable one is still examined.
func gitMayTake(r string) (bool, error) {
	names := []string{"HEAD", "objects", "refs"}
	if _, err := os.Lstat(filepath.Join(r, "commondir")); err == nil {
		names = names[:1]
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(r, name)); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return true, nil
}

func (c *checker) remoteReferencePath(p string, directory bool, depth int, budget *int, seen map[string]bool) (Reason, error) {
	if err := c.ctx.Err(); err != nil {
		return "", err
	}
	if depth > remoteRefDepthLimit {
		return "", errors.New("remote refs nested too deeply")
	}
	resolved, reason, err := c.walk(p)
	if err != nil || reason != "" {
		return reason, err
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		if !directory && fi.Mode().IsRegular() {
			return "", nil
		}
		return "", errors.New("unexpected remote reference file type")
	}
	if !directory {
		return "", errors.New("packed-refs is a directory")
	}
	if seen[resolved] {
		return "", nil
	}
	seen[resolved] = true
	f, err := os.Open(resolved)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for {
		entries, readErr := f.ReadDir(128)
		*budget -= len(entries)
		if *budget < 0 {
			return "", errors.New("too many remote reference entries")
		}
		for _, e := range entries {
			child := filepath.Join(resolved, e.Name())
			// Stat follows directory links; walk below still checks their
			// intermediate paths before any contents are enumerated.
			childPath, reason, err := c.walk(child)
			if err != nil || reason != "" {
				return reason, err
			}
			info, err := os.Stat(childPath)
			if err != nil {
				return "", err
			}
			if reason, err := c.remoteReferencePath(child, info.IsDir(), depth+1, budget, seen); err != nil || reason != "" {
				return reason, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return "", nil
		} else if readErr != nil {
			return "", readErr
		}
		if err := c.ctx.Err(); err != nil {
			return "", err
		}
	}
}
