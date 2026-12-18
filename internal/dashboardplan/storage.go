package dashboardplan

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/nativehttp"
)

const journalName = "plans.json"
const maxJournal = 1 << 20

var errAbsent = errors.New("absent route plan journal")

type journal struct {
	Version  int                `json:"version"`
	Instance string             `json:"instance"`
	Requests map[string]Request `json:"requests"`
}

type disk struct {
	root   *os.Root
	lock   *os.File
	broken bool
}

func openDisk(path string, create bool) (*disk, error) {
	root, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return nil, ErrStorage
	}
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := nativehttp.OpenPrivateFile(root, "repository.lock", flags)
	if err != nil {
		root.Close()
		return nil, ErrStorage
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		root.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, ErrStorage
	}
	d := &disk{root: root, lock: f}
	if create {
		dir, err := root.Open(".")
		if err != nil {
			d.close()
			return nil, ErrStorage
		}
		entries, err := dir.ReadDir(2)
		err = errors.Join(err, dir.Close())
		if err != nil && !errors.Is(err, io.EOF) || len(entries) != 1 || entries[0].Name() != "repository.lock" {
			d.close()
			return nil, ErrStorage
		}
	}
	return d, nil
}

func (d *disk) close() error {
	err := syscall.Flock(int(d.lock.Fd()), syscall.LOCK_UN)
	err = errors.Join(err, d.lock.Close(), d.root.Close())
	if err != nil {
		return ErrStorage
	}
	return nil
}

func (d *disk) read() (journal, error) {
	if d.broken {
		return journal{}, ErrStorage
	}
	f, err := nativehttp.OpenPrivateFile(d.root, journalName, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return journal{}, errAbsent
	}
	if err != nil {
		return journal{}, ErrStorage
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxJournal+1))
	if err != nil || len(data) > maxJournal {
		return journal{}, ErrStorage
	}
	var j journal
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&j) != nil || decoder.Decode(new(any)) != io.EOF || j.Version != 1 || !hexID(j.Instance, 64) || j.Requests == nil || len(j.Requests) > maxRequests {
		return journal{}, ErrStorage
	}
	for key, p := range j.Requests {
		if !hexID(key, 32) || p.ID != key || !validBinding(p.Binding) || p.Binding.Instance != j.Instance || p.Revision == 0 || p.ExpiresMS <= 0 ||
			(p.State != Unverified && p.State != Cancelled && p.State != Expired) ||
			p.Plan.Status != instance.RemotePlanUnverified || len(p.Plan.Choice.URL) > 512 || !hexID(p.Plan.Version, 64) || !hexID(p.Plan.BaseVersion, 64) {
			return journal{}, ErrStorage
		}
	}
	// A plan is never exposed until ValidateRemoteDashboardPlan checks it
	// against explicit current source bytes in Load/Save. Status/Cancel only
	// return metadata. They can retire stale intent without resuming its plan.
	return j, nil
}

func (d *disk) write(j journal) (err error) {
	if d.broken {
		return ErrStorage
	}
	defer func() {
		if err != nil {
			// In particular, a rename followed by a failed directory sync has
			// uncertain durability. Refuse further work until close/reopen.
			d.broken = true
			err = ErrStorage
		}
	}()
	data, err := json.Marshal(j)
	if err != nil || len(data) > maxJournal {
		return ErrStorage
	}
	// Refuse to replace links, foreign files or unsafe permissions. All
	// files opened/written are below the pinned private directory.
	if f, e := nativehttp.OpenPrivateFile(d.root, journalName, os.O_RDONLY); e == nil {
		if e = f.Close(); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := ".plans-" + hex.EncodeToString(nonce[:])
	f, err := nativehttp.OpenPrivateFile(d.root, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	// A process crash can leave this private scratch file. Reopen ignores it;
	// automatic cleanup must not delete another writer's possible evidence.
	defer d.root.Remove(name) // Only this call's newly created scratch file.
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err := d.root.Rename(name, journalName); err != nil {
		return err
	}
	dir, err := d.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
