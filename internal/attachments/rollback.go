package attachments

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"sync"
)

const recoveryDirectory = ".attachment-rollbacks"

type rollbackCopy struct{ name, identity string }
type rollbackCopies struct {
	root    *os.Root
	files   []rollbackCopy
	manager *Manager
	origin  int64
	release func()
}

// done runs after the creating transaction finishes. No file is unlinked:
// unpublished copies move into private recovery storage outside any worker's
// state directory. Open descriptors keep writing the retained inode. The caller
// retains in place on a committed or uncertain transaction outcome.
func (r *rollbackCopies) done(retain bool) {
	if r.release != nil {
		defer r.release()
	}
	root := r.root
	r.root = nil
	if root == nil {
		return
	}
	defer root.Close()
	if retain || len(r.files) == 0 {
		return
	}
	recovery, err := r.manager.recoveryRoot(r.origin)
	if err != nil {
		return
	}
	defer recovery.Close()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return
	}
	name := hex.EncodeToString(nonce[:])
	if err := recovery.Mkdir(name, 0700); err != nil {
		return
	}
	before, err := recovery.Lstat(name)
	if err != nil || !before.IsDir() {
		return
	}
	isolated, err := recovery.OpenRoot(name)
	if err != nil {
		return
	}
	defer isolated.Close()
	at, err := isolated.Stat(".")
	if err != nil || !os.SameFile(before, at) {
		return
	}
	from, err := root.Open(".")
	if err != nil {
		return
	}
	defer from.Close()
	to, err := isolated.Open(".")
	if err != nil {
		return
	}
	defer to.Close()
	for _, copy := range r.files {
		st, err := root.Lstat(copy.name)
		if err != nil || fileIdentity(st) != copy.identity {
			continue
		}
		// Atomic no-replace relocation never removes the last link to the
		// inode, even when an already-open editor writes after this check.
		if err := relocateCopy(int(from.Fd()), copy.name, int(to.Fd()), copy.name); err != nil {
			continue
		}
		// Even a replacement racing this move remains in recovery. Never
		// restore it into a session number another creation could now use.
	}
}

func (m *Manager) recoveryRoot(origin int64) (*os.Root, error) {
	if origin <= 0 {
		return nil, errCopy
	}
	return m.openDirectories([]string{"state", recoveryDirectory, strconv.FormatInt(origin, 10)})
}

// Recovery remains inside the originating session's conservative byte budget.
// Unknown entries refuse measurement; no recovery garbage collection is used.
func (m *Manager) reserveRecovery(origin int64, projected int64) (func(), error) {
	m.recoveryMu.Lock()
	defer m.recoveryMu.Unlock()
	limit := int64(SessionLimit)
	if origin <= 0 || projected < 0 || projected > limit {
		return nil, errNoRoom
	}
	source, err := m.directory(origin)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	n, err := used(source)
	if err != nil {
		return nil, err
	}
	recovery, err := m.recoveryRoot(origin)
	if err != nil {
		return nil, err
	}
	defer recovery.Close()
	count := 0
	retained, err := recoveryBytes(recovery, 0, &count)
	if err != nil {
		return nil, err
	}
	pending := m.recoveryReserved[origin]
	if n > limit || retained > limit || pending > limit || n+retained+pending+projected > limit {
		return nil, errNoRoom
	}
	if m.recoveryReserved == nil {
		m.recoveryReserved = make(map[int64]int64)
	}
	m.recoveryReserved[origin] += projected
	var once sync.Once
	return func() {
		once.Do(func() {
			m.recoveryMu.Lock()
			defer m.recoveryMu.Unlock()
			m.recoveryReserved[origin] -= projected
			if m.recoveryReserved[origin] == 0 {
				delete(m.recoveryReserved, origin)
			}
		})
	}, nil
}

// recoveryHeld is what recovery takes from session origin's budget now:
// the copies it retains and the reservations of starts still being made.
func (m *Manager) recoveryHeld(origin int64) (int64, error) {
	m.recoveryMu.Lock()
	defer m.recoveryMu.Unlock()
	recovery, err := m.recoveryRoot(origin)
	if err != nil {
		return 0, err
	}
	defer recovery.Close()
	count := 0
	retained, err := recoveryBytes(recovery, 0, &count)
	return retained + m.recoveryReserved[origin], err
}

func recoveryBytes(root *os.Root, depth int, count *int) (int64, error) {
	if depth > 1 {
		return 0, errCopy
	}
	dir, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(501)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	var total int64
	for _, entry := range entries {
		*count = *count + 1
		if *count > 500 {
			return 0, fmt.Errorf("recovery entry limit: %w", errNoRoom)
		}
		st, err := root.Lstat(entry.Name())
		if err != nil {
			return 0, err
		}
		switch {
		case st.Mode().IsRegular():
			if st.Size() < 0 || st.Size() > math.MaxInt64-total {
				return 0, errCopy
			}
			total += st.Size()
		case st.IsDir():
			sub, err := root.OpenRoot(entry.Name())
			if err != nil {
				return 0, err
			}
			opened, err := sub.Stat(".")
			if err != nil || !os.SameFile(st, opened) {
				sub.Close()
				return 0, errCopy
			}
			size, err := recoveryBytes(sub, depth+1, count)
			sub.Close()
			if err != nil {
				return 0, err
			}
			if size > math.MaxInt64-total {
				return 0, errCopy
			}
			total += size
		default:
			return 0, errCopy
		}
	}
	return total, nil
}
