package machineio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
)

// relocationFixture is a disposable session directory whose events source was
// read under one identity and then replaced by a byte-preserving copy, the way
// a stopped root is copied to another filesystem.
type relocationFixture struct {
	t        *testing.T
	l        *Local
	events   string
	original string
	sentinel string
	data     []byte
	old      Source
}

func newRelocationFixture(t *testing.T, data []byte) *relocationFixture {
	t.Helper()
	dir := t.TempDir()
	f := &relocationFixture{t: t, l: &Local{Dir: dir}, events: filepath.Join(dir, host.EventsFile),
		original: filepath.Join(dir, "events.before-copy"), sentinel: filepath.Join(dir, "sentinel"), data: data}
	if err := os.WriteFile(f.events, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.sentinel, []byte("sentinel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := f.l.Source(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	f.old = old
	// Keep the original inode alive so the copy cannot reuse its identity.
	if err := os.Rename(f.events, f.original); err != nil {
		t.Fatal(err)
	}
	f.copyTo(f.events, data)
	return f
}

func (f *relocationFixture) copyTo(p string, data []byte) {
	f.t.Helper()
	if err := os.WriteFile(p, data, 0600); err != nil {
		f.t.Fatal(err)
	}
}

func digestOf(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// ranges splits [0, end) of the fixture's original bytes at cuts.
func (f *relocationFixture) ranges(end int64, cuts ...int64) []RetainedRange {
	var out []RetainedRange
	start := int64(0)
	for _, c := range append(cuts, end) {
		out = append(out, RetainedRange{Start: start, End: c, Digest: digestOf(f.data[start:c])})
		start = c
	}
	return out
}

func (f *relocationFixture) verify(ranges []RetainedRange) (Source, error) {
	return f.l.VerifyRelocated(context.Background(), RelocationEvidence{Old: f.old, Ranges: ranges})
}

// unchanged checks that verification wrote nothing: the copy, the original
// and the sentinel keep their bytes.
func (f *relocationFixture) unchanged(copyBytes []byte) {
	f.t.Helper()
	for p, want := range map[string][]byte{f.events: copyBytes, f.original: f.data, f.sentinel: []byte("sentinel\n")} {
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, want) {
			f.t.Fatalf("%s changed: %q %v", filepath.Base(p), got, err)
		}
	}
}

func wantNoProof(t *testing.T, src Source, err error, state string) {
	t.Helper()
	if src != (Source{}) {
		t.Fatalf("got proof %+v", src)
	}
	if state == "" {
		if err == nil {
			t.Fatal("want refusal, got success")
		}
		return
	}
	var read *ReadError
	if !errors.As(err, &read) || read.State != state {
		t.Fatalf("want %s, got %v", state, err)
	}
}

func eventLines(n int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < n; i++ {
		b.WriteString(`{"n":`)
		b.WriteString(strings.Repeat("7", i%13+1))
		b.WriteString("}\n")
	}
	return b.Bytes()
}

func TestVerifyRelocatedAcceptsByteCopy(t *testing.T) {
	data := eventLines(3*MaxRead + 123)
	f := newRelocationFixture(t, data)
	// Bytes after the last retained range are unconsumed events.
	end := int64(len(data) - 40)
	src, err := f.verify(f.ranges(end, 10, MaxRead+7, 2*MaxRead+9))
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(f.events)
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "" || src.Generation != generation(st) || src.Handle != src.Generation || src.Generation == f.old.Generation {
		t.Fatalf("proof %+v, old %+v, observed %s", src, f.old, generation(st))
	}
	f.unchanged(data)

	// The proof is separate: a normal read still refuses the copy.
	_, err = f.l.Read(context.Background(), f.old, 0, MaxRead)
	var read *ReadError
	if !errors.As(err, &read) || read.State != "replaced" {
		t.Fatalf("Local.Read accepted the copy: %v", err)
	}
}

func TestVerifyRelocatedRejectsChangedEarlierRange(t *testing.T) {
	data := eventLines(2*MaxRead + 50)
	f := newRelocationFixture(t, data)
	changed := bytes.Clone(data)
	changed[5] ^= 0x20 // same size; only the first retained range differs
	f.copyTo(f.events, changed)
	src, err := f.verify(f.ranges(int64(len(data)), 100, MaxRead+3))
	wantNoProof(t, src, err, "changed")
	f.unchanged(changed)
}

func TestVerifyRelocatedRequiresNewIdentity(t *testing.T) {
	data := eventLines(500)
	f := newRelocationFixture(t, data)
	// Evidence recorded under the copy's own identity is not a relocation.
	st, err := os.Stat(f.events)
	if err != nil {
		t.Fatal(err)
	}
	f.old = Source{Handle: generation(st), Generation: generation(st)}
	src, err := f.verify(f.ranges(int64(len(data))))
	wantNoProof(t, src, err, "not_relocated")
	f.unchanged(data)
}

func TestVerifyRelocatedRejectsShortAndUnreadableCandidates(t *testing.T) {
	data := eventLines(1000)
	t.Run("truncated", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		f.copyTo(f.events, data[:600])
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "truncated")
	})
	t.Run("missing", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		if err := os.Remove(f.events); err != nil {
			t.Fatal(err)
		}
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "missing")
	})
	t.Run("directory", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		if err := os.Remove(f.events); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(f.events, 0700); err != nil {
			t.Fatal(err)
		}
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "unreadable")
	})
	t.Run("symlink", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		other := filepath.Join(t.TempDir(), "elsewhere")
		f.copyTo(other, data)
		if err := os.Remove(f.events); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, f.events); err != nil {
			t.Fatal(err)
		}
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "unreadable")
	})
	t.Run("fifo", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		if err := os.Remove(f.events); err != nil {
			t.Fatal(err)
		}
		if err := mkfifo(f.events); err != nil {
			t.Skip(err)
		}
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "unreadable")
	})
	t.Run("permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		f := newRelocationFixture(t, data)
		if err := os.Chmod(f.events, 0); err != nil {
			t.Fatal(err)
		}
		src, err := f.verify(f.ranges(int64(len(data))))
		wantNoProof(t, src, err, "unreadable")
	})
}

func TestVerifyRelocatedRejectsIncompleteEvidence(t *testing.T) {
	data := eventLines(1000)
	f := newRelocationFixture(t, data)
	good := f.ranges(int64(len(data)), 200, 400)
	edit := func(fn func([]RetainedRange) []RetainedRange) []RetainedRange {
		return fn(append([]RetainedRange(nil), good...))
	}
	cases := map[string]struct {
		old    Source
		ranges []RetainedRange
	}{
		"no ranges": {f.old, nil},
		"gap":       {f.old, edit(func(r []RetainedRange) []RetainedRange { return append(r[:1], r[2:]...) })},
		"leading gap": {f.old, []RetainedRange{
			{Start: 200, End: 400, Digest: digestOf(f.data[200:400])},
			{Start: 400, End: int64(len(data)), Digest: digestOf(f.data[400:])},
		}},
		"overlap":        {f.old, edit(func(r []RetainedRange) []RetainedRange { r[1].Start = 150; return r })},
		"unordered":      {f.old, edit(func(r []RetainedRange) []RetainedRange { r[0], r[1] = r[1], r[0]; return r })},
		"unknown digest": {f.old, edit(func(r []RetainedRange) []RetainedRange { r[1].Digest = ""; return r })},
		"short digest":   {f.old, edit(func(r []RetainedRange) []RetainedRange { r[1].Digest = r[1].Digest[:10]; return r })},
		"upper digest":   {f.old, edit(func(r []RetainedRange) []RetainedRange { r[1].Digest = strings.ToUpper(r[1].Digest); return r })},
		"inverted range": {f.old, edit(func(r []RetainedRange) []RetainedRange {
			return []RetainedRange{{Start: 10, End: 5, Digest: r[0].Digest}}
		})},
		"negative start": {f.old, edit(func(r []RetainedRange) []RetainedRange {
			return []RetainedRange{{Start: -1, End: 5, Digest: r[0].Digest}}
		})},
		"empty coverage": {f.old, []RetainedRange{{Start: 0, End: 0, Digest: digestOf(nil)}}},
		"unknown old":    {Source{}, good},
		"inconsistent":   {Source{Handle: "h", Generation: f.old.Generation}, good},
		"adapter source": {Source{Name: f.events, Handle: f.old.Handle, Generation: f.old.Generation}, good},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			src, err := f.l.VerifyRelocated(context.Background(), RelocationEvidence{Old: c.old, Ranges: c.ranges})
			wantNoProof(t, src, err, "")
		})
	}
	f.unchanged(data)
	if _, err := f.verify(good); err != nil {
		t.Fatalf("complete evidence: %v", err)
	}
}

func TestVerifyRelocatedRejectsChangeDuringObservation(t *testing.T) {
	data := eventLines(3 * MaxRead)
	ranges := func(f *relocationFixture) []RetainedRange { return f.ranges(int64(len(data)), MaxRead, 2*MaxRead) }
	during := func(t *testing.T, change func()) {
		t.Helper()
		calls := 0
		afterRelocationChunk = func() {
			if calls++; calls == 1 {
				change()
			}
		}
		t.Cleanup(func() { afterRelocationChunk = nil })
	}
	t.Run("replaced", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		during(t, func() {
			// Same bytes under a new identity: the pinned file is no longer
			// the one the path names.
			tmp := f.events + ".tmp"
			f.copyTo(tmp, data)
			if err := os.Rename(tmp, f.events); err != nil {
				t.Error(err)
			}
		})
		src, err := f.verify(ranges(f))
		wantNoProof(t, src, err, "replaced")
	})
	t.Run("appended", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		during(t, func() {
			w, err := os.OpenFile(f.events, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Error(err)
				return
			}
			w.WriteString("{}\n")
			w.Close()
		})
		src, err := f.verify(ranges(f))
		wantNoProof(t, src, err, "changed")
	})
	t.Run("rewritten with restored mtime", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		during(t, func() {
			// The first chunk is already hashed; rewrite it in place and put
			// the modification time back. File times may be coarse (one
			// kernel tick), so let the change time move past the copy's.
			time.Sleep(50 * time.Millisecond)
			st, err := os.Stat(f.events)
			if err != nil {
				t.Error(err)
				return
			}
			w, err := os.OpenFile(f.events, os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			w.WriteAt([]byte("X"), 5)
			w.Close()
			if err := os.Chtimes(f.events, st.ModTime(), st.ModTime()); err != nil {
				t.Error(err)
			}
		})
		src, err := f.verify(ranges(f))
		wantNoProof(t, src, err, "changed")
	})
	t.Run("cancelled", func(t *testing.T) {
		f := newRelocationFixture(t, data)
		ctx, cancel := context.WithCancel(context.Background())
		during(t, cancel)
		src, err := f.l.VerifyRelocated(ctx, RelocationEvidence{Old: f.old, Ranges: ranges(f)})
		if src != (Source{}) || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled verification: %+v %v", src, err)
		}
		f.unchanged(data)
	})
}

func mkfifo(p string) error { return syscall.Mkfifo(p, 0600) }
