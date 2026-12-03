package attachments

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"syscall"
)

type rollbackCopy struct{ name, identity, digest string }
type rollbackCopies struct {
	root  *os.Root
	files []rollbackCopy
}

// done runs after the creating transaction finishes. These files were created
// exclusively by this invocation and were never published to an agent on
// rollback. Keep anything whose identity, bytes, links or permissions changed.
// A crash before this cleanup intentionally leaves uncertain copies untouched.
// The caller must retain on a committed or uncertain transaction outcome.
func (r *rollbackCopies) done(committed bool) {
	root := r.root
	r.root = nil
	if root == nil {
		return
	}
	defer root.Close()
	if committed {
		return
	}
	for _, copy := range r.files {
		// Isolate before checking: a replacement at the old generated name must
		// never be unlinked after a stale identity/content check.
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			continue
		}
		name := ".rollback-" + hex.EncodeToString(nonce[:])
		if err := root.Mkdir(name, 0700); err != nil {
			continue
		}
		before, err := root.Lstat(name)
		if err != nil || !before.IsDir() {
			continue
		}
		isolated, err := root.OpenRoot(name)
		if err != nil {
			continue
		}
		at, err := isolated.Stat(".")
		if err != nil || !os.SameFile(before, at) {
			isolated.Close()
			continue
		}
		if err := root.Rename(copy.name, name+"/"+copy.name); err != nil {
			isolated.Close()
			root.Remove(name)
			continue
		}
		if rollbackUnchanged(isolated, copy) {
			isolated.Remove(copy.name)
		} else {
			// Keep the isolated link even if the old name can be restored, as an
			// open editor descriptor might still be changing the preserved inode.
			root.Link(name+"/"+copy.name, copy.name)
		}
		isolated.Close()
		root.Remove(name) // only an empty directory created by this invocation
	}
}

func rollbackUnchanged(root *os.Root, copy rollbackCopy) bool {
	f, err := root.OpenFile(copy.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > FileLimit || fileIdentity(st) != copy.identity || st.Mode().Perm() != 0400 {
		return false
	}
	at, ok := st.Sys().(*syscall.Stat_t)
	if !ok || at.Nlink != 1 {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, FileLimit+1))
	if err != nil || hash(b) != copy.digest {
		return false
	}
	end, err := root.Lstat(copy.name)
	return err == nil && os.SameFile(st, end) && end.Mode().Perm() == 0400 && end.Size() == st.Size() && end.ModTime().Equal(st.ModTime())
}
