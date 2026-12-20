package main

import (
	"path/filepath"
	"strings"
)

// fileMount is one mounted filesystem, as the system lists it, for proving
// that a confined thread's directory shares no directory with a private
// tree through a mount: a bind mount, which shows a directory of a
// filesystem a second time, or a mount below the thread's directory.
type fileMount struct {
	dev   string // the filesystem; "" when it is not proved local: a proxy can show any directory
	root  string // the filesystem's directory shown at point, "/" for its root
	point string // where it is mounted
}

// under reports whether p is dir or below it, component by component.
func under(p, dir string) bool {
	if p == dir || dir == string(filepath.Separator) {
		return true
	}
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

// mountOf returns the mount p is on: of those mounted at p or above it, the
// deepest, and of those at one place the last listed, which hides the rest.
func mountOf(mounts []fileMount, p string) (fileMount, bool) {
	var best fileMount
	found := false
	for _, m := range mounts {
		if under(p, m.point) && (!found || len(m.point) >= len(best.point)) {
			best, found = m, true
		}
	}
	return best, found
}

// fsPath names directory p by its filesystem and its path inside it, the
// same for every mount that shows it.
func fsPath(mounts []fileMount, p string) (dev, path string, ok bool) {
	m, ok := mountOf(mounts, p)
	if !ok || m.dev == "" {
		return "", "", false
	}
	rel, err := filepath.Rel(m.point, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	return m.dev, filepath.Join(m.root, rel), true
}

// mountsSeparate reports whether mounts prove that publish, every spelling
// of the directory files are published from, shares no directory with any
// of private through a mount: nothing is mounted below publish, its
// filesystem is proved, in it publish neither holds nor lies in a private
// directory, and nothing mounted below a private directory shows publish.
// Spellings are absolute and clean. A mount below publish is refused even
// when it looks harmless: what it shows cannot be told from its name.
func mountsSeparate(mounts []fileMount, publish, private []string) bool {
	if len(mounts) == 0 || len(publish) == 0 {
		return false
	}
	for _, pub := range publish {
		for _, m := range mounts {
			if m.point != pub && under(m.point, pub) {
				return false
			}
		}
		pd, pp, ok := fsPath(mounts, pub)
		if !ok {
			return false
		}
		for _, q := range private {
			qd, qp, ok := fsPath(mounts, q)
			if !ok {
				return false
			}
			if pd == qd && (under(pp, qp) || under(qp, pp)) {
				return false
			}
			for _, m := range mounts {
				if m.point == q || !under(m.point, q) {
					continue
				}
				if m.dev == "" || m.dev == pd && (under(pp, m.root) || under(m.root, pp)) {
					return false
				}
			}
		}
	}
	return true
}
