package machineio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// RetainedRange is one byte range [Start, End) of a local events source that
// was consumed earlier, with the lowercase hex SHA-256 of exactly those bytes.
type RetainedRange struct {
	Start, End int64
	Digest     string
}

// RelocationEvidence is what a caller already retained about a local events
// source before its identity changed: the identity it was read under and the
// ranges it consumed. Ranges must start at offset 0, be ordered and
// contiguous; a leading or inner gap or a range without a digest is unknown
// evidence, never a match.
type RelocationEvidence struct {
	Old    Source
	Ranges []RetainedRange
}

// afterRelocationChunk lets tests change the candidate between chunks.
var afterRelocationChunk func()

// VerifyRelocated reports whether the session's events source, now under a
// different identity, still holds every retained byte. It only reads: on
// success it returns the identity it observed, which is evidence for a later
// rebind, not permission to adopt the file. The caller must pin or revalidate
// that identity through its own commit. Only the session directory's events
// source is accepted, never a worker or adapter pathname.
func (l *Local) VerifyRelocated(ctx context.Context, ev RelocationEvidence) (Source, error) {
	if err := ev.validate(); err != nil {
		return Source{}, err
	}
	p := l.path("")
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Source{}, readError(err)
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return Source{}, readError(err)
	}
	gen := generation(before)
	if !before.Mode().IsRegular() || gen == "" {
		return Source{}, &ReadError{State: "unreadable"}
	}
	if gen == ev.Old.Generation {
		return Source{}, &ReadError{State: "not_relocated"}
	}
	end := ev.Ranges[len(ev.Ranges)-1].End
	if before.Size() < end {
		return Source{}, &ReadError{State: "truncated"}
	}
	var pinned unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &pinned); err != nil {
		return Source{}, readError(err)
	}
	buf := make([]byte, MaxRead)
	for _, r := range ev.Ranges {
		h := sha256.New()
		for off := r.Start; off < r.End; {
			if err := ctx.Err(); err != nil {
				return Source{}, err
			}
			n := int(min(int64(len(buf)), r.End-off))
			got, err := f.ReadAt(buf[:n], off)
			if got != n {
				if err == nil || err == io.EOF {
					return Source{}, &ReadError{State: "truncated"}
				}
				return Source{}, readError(err)
			}
			h.Write(buf[:n])
			off += int64(n)
			if afterRelocationChunk != nil {
				afterRelocationChunk()
			}
		}
		if hex.EncodeToString(h.Sum(nil)) != r.Digest {
			return Source{}, &ReadError{State: "changed"}
		}
	}
	if err := ctx.Err(); err != nil {
		return Source{}, err
	}
	// The pinned descriptor proves the bytes; the path must still name it.
	// Check the path first: replacing it can also touch the pinned file.
	var named unix.Stat_t
	if err := unix.Lstat(p, &named); err != nil {
		return Source{}, readError(err)
	}
	if named.Dev != pinned.Dev || named.Ino != pinned.Ino {
		return Source{}, &ReadError{State: "replaced"}
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &after); err != nil {
		return Source{}, readError(err)
	}
	if !sameObservation(pinned, after) || !sameObservation(pinned, named) {
		return Source{}, &ReadError{State: "changed"}
	}
	return Source{Handle: gen, Generation: gen}, nil
}

// sameObservation compares the change time too: a writer can restore the
// modification time, but not the change time, after rewriting hashed bytes.
// A link-count or mode change during the read also moves the change time and
// gives "changed": that fails safe.
func sameObservation(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size &&
		a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func (ev RelocationEvidence) validate() error {
	bad := func(why string) error { return errors.New("session relocation: " + why) }
	if ev.Old.Name != "" {
		return bad("only the local events source can be verified")
	}
	if ev.Old.Generation == "" || ev.Old.Handle != ev.Old.Generation {
		return bad("old identity is unknown")
	}
	if len(ev.Ranges) == 0 {
		return bad("no retained ranges")
	}
	covered := int64(0)
	for i, r := range ev.Ranges {
		if r.Start < 0 || r.End < r.Start {
			return bad("invalid retained range")
		}
		if i == 0 && r.Start != 0 {
			return bad("retained ranges do not start at the beginning")
		}
		if i > 0 && r.Start != ev.Ranges[i-1].End {
			return bad("retained ranges are not contiguous")
		}
		if len(r.Digest) != sha256.Size*2 {
			return bad("retained range has no digest")
		}
		if d, err := hex.DecodeString(r.Digest); err != nil || hex.EncodeToString(d) != r.Digest {
			return bad("retained digest is not lowercase hex")
		}
		covered += r.End - r.Start
	}
	if covered == 0 {
		return bad("retained ranges cover no bytes")
	}
	return nil
}
