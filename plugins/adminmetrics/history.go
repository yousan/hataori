package adminmetrics

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

const headerSize = 64
const recordSize = 160

// HistoryBytes is an exact upper bound, independent of the number of samples.
const HistoryBytes = headerSize + HistorySlots*recordSize
const historyMagic = "hataori-metrics-history-v1"

var errBackwardsClock = errors.New("sample clock moved backwards")

var statuses = []Status{OK, Missing, Unsupported, Unavailable}
var reasons = []Reason{"", NoSample, Warmup, CounterReset, ReadFailed, PlatformUnsupported, AccessUnavailable, VisibilityChanged}

// History is a fixed-size ring. Only its validated private file is ever changed.
// It holds numeric observations and a visibility digest, not thread metadata.
type History struct {
	mu                  sync.Mutex
	file                *os.File
	rows                [HistorySlots]Sample
	interval, retention int64
}

func OpenHistory(directory string, interval, retention int64) (*History, error) {
	if interval < 60 || interval > 3600 || interval%60 != 0 || retention < interval || retention > MaxRange {
		return nil, errors.New("invalid history settings")
	}
	parent, e := os.Lstat(directory)
	if !filepath.IsAbs(directory) || e != nil || !parent.IsDir() {
		return nil, errors.New("invalid plugin state directory")
	}
	// Pin both directories and compare identities before any child write. A
	// concurrent replacement of the checked path must not redirect history.
	parentRoot, e := checkedRoot(func() (*os.Root, error) { return os.OpenRoot(directory) }, parent)
	if e != nil {
		return nil, e
	}
	defer parentRoot.Close()
	if e := parentRoot.Mkdir("resource-history-v1", 0700); e != nil && !os.IsExist(e) {
		return nil, errors.New("history directory unavailable")
	}
	info, e := parentRoot.Lstat("resource-history-v1")
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("history directory must be private")
	}
	root, e := checkedRoot(func() (*os.Root, error) { return parentRoot.OpenRoot("resource-history-v1") }, info)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	created := false
	f, e := root.OpenFile("samples.bin", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e == nil {
		created = true
	} else if os.IsExist(e) {
		before, err := root.Lstat("samples.bin")
		if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 {
			return nil, errors.New("unsafe history file")
		}
		f, e = root.OpenFile("samples.bin", os.O_RDWR, 0)
		if e == nil {
			after, err := f.Stat()
			if err != nil || !os.SameFile(before, after) {
				f.Close()
				return nil, errors.New("history file changed")
			}
		}
	}
	if e != nil {
		return nil, errors.New("history unavailable")
	}
	fail := func() (*History, error) {
		f.Close()
		return nil, errors.New("history invalid or in use; existing data preserved")
	}
	if e := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return fail()
	}
	info, e = f.Stat()
	if e != nil {
		return fail()
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
		return fail()
	}
	header := make([]byte, headerSize)
	copy(header, historyMagic)
	binary.LittleEndian.PutUint64(header[32:], uint64(interval))
	binary.LittleEndian.PutUint64(header[40:], uint64(retention))
	if created {
		if f.Truncate(HistoryBytes) != nil {
			return fail()
		}
		if _, e = f.WriteAt(header, 0); e != nil {
			return fail()
		}
		if f.Sync() != nil {
			return fail()
		}
	} else {
		actual := make([]byte, headerSize)
		if info.Size() != HistoryBytes {
			return fail()
		}
		if _, e = f.ReadAt(actual, 0); e != nil || string(actual) != string(header) {
			return fail()
		}
	}
	h := &History{file: f, interval: interval, retention: retention}
	buf := make([]byte, recordSize)
	for i := range h.rows {
		if _, e = f.ReadAt(buf, int64(headerSize+i*recordSize)); e != nil && e != io.EOF {
			return fail()
		}
		if s, ok := decodeSample(buf); ok {
			h.rows[i] = s
		}
	}
	return h, nil
}

// checkedRoot is also exercised with a deterministic path substitution in tests.
func checkedRoot(open func() (*os.Root, error), before os.FileInfo) (*os.Root, error) {
	root, e := open()
	if e != nil {
		return nil, errors.New("history directory unavailable")
	}
	after, e := root.Stat(".")
	if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		root.Close()
		return nil, errors.New("history directory changed")
	}
	return root, nil
}

func encodeSample(s Sample) []byte {
	b := make([]byte, recordSize)
	binary.LittleEndian.PutUint64(b, uint64(s.At))
	copy(b[8:40], s.Visibility[:])
	for i, o := range s.Values {
		off := 40 + i*10
		for k, v := range statuses {
			if o.Status == v {
				b[off] = byte(k)
			}
		}
		for k, v := range reasons {
			if o.Reason == v {
				b[off+1] = byte(k)
			}
		}
		if o.Value != nil {
			binary.LittleEndian.PutUint64(b[off+2:], math.Float64bits(*o.Value))
		}
	}
	binary.LittleEndian.PutUint32(b[recordSize-4:], crc32.ChecksumIEEE(b[:recordSize-4]))
	return b
}
func decodeSample(b []byte) (Sample, bool) {
	s := Sample{}
	if len(b) != recordSize || crc32.ChecksumIEEE(b[:recordSize-4]) != binary.LittleEndian.Uint32(b[recordSize-4:]) {
		return s, false
	}
	s.At = int64(binary.LittleEndian.Uint64(b))
	if s.At <= 0 {
		return Sample{}, false
	}
	copy(s.Visibility[:], b[8:40])
	for i := range s.Values {
		off := 40 + i*10
		if int(b[off]) >= len(statuses) || int(b[off+1]) >= len(reasons) {
			return Sample{}, false
		}
		o := Observation{Status: statuses[b[off]], Reason: reasons[b[off+1]]}
		if o.Status == OK {
			o = value(math.Float64frombits(binary.LittleEndian.Uint64(b[off+2:])))
			if o.Status != OK {
				return Sample{}, false
			}
		}
		s.Values[i] = o
	}
	return s, true
}
func (h *History) putLocked(i int, s Sample) error {
	b := make([]byte, recordSize)
	if s.At != 0 {
		b = encodeSample(s)
	}
	if _, e := h.file.WriteAt(b, int64(headerSize+i*recordSize)); e != nil {
		return errors.New("history write failed")
	}
	if s.At == 0 {
		h.rows[i] = Sample{}
	} else {
		h.rows[i], _ = decodeSample(b)
	}
	return nil
}
func (h *History) pruneLocked(now int64) error {
	for i, s := range h.rows {
		if s.At != 0 && s.At < now-h.retention {
			if e := h.putLocked(i, Sample{}); e != nil {
				return e
			}
		}
	}
	return nil
}
func (h *History) Add(s Sample) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.At <= 0 || s.At%h.interval != 0 {
		return errors.New("unaligned sample")
	}
	// Preserve observed history and downtime gaps during an ordinary rollback.
	// The retained high-water mark rejects repeated/past-labelled ticks. Ignore
	// implausible marks more than retention ahead, so a bad far-future record
	// cannot suspend every slot indefinitely; still preserve its occupied slot.
	for _, old := range h.rows {
		if old.At >= s.At && old.At-s.At <= h.retention {
			return errBackwardsClock
		}
	}
	if h.rows[(s.At/h.interval)%HistorySlots].At > s.At {
		return errBackwardsClock
	}
	for _, o := range s.Values {
		if o.Status == OK {
			if o.Value == nil || value(*o.Value).Status != OK {
				return errors.New("invalid observation")
			}
		} else if o.Value != nil {
			return errors.New("invalid missing observation")
		}
		valid := false
		for _, v := range statuses {
			if o.Status == v {
				valid = true
			}
		}
		if !valid {
			return errors.New("invalid status")
		}
		valid = false
		for _, v := range reasons {
			if o.Reason == v {
				valid = true
			}
		}
		if !valid {
			return errors.New("invalid reason")
		}
	}
	if e := h.pruneLocked(s.At); e != nil {
		return e
	}
	if e := h.putLocked(int((s.At/h.interval)%HistorySlots), s); e != nil {
		return e
	}
	if h.file.Sync() != nil {
		return errors.New("history sync failed")
	}
	return nil
}
func (h *History) Prune(now int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.pruneLocked(now); e != nil {
		return e
	}
	return h.file.Sync()
}
func (h *History) Close() error { return h.file.Close() }
