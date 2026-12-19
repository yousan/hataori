package slack

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
)

var (
	errUploadSourceInput   = errors.New("slack: invalid upload source size or limit")
	errUploadSourceOpen    = errors.New("slack: cannot open upload source")
	errUploadSourceRegular = errors.New("slack: upload source must be a regular file")
	errUploadSourceChanged = errors.New("slack: upload source length changed")
	errUploadSourceLimit   = errors.New("slack: upload source exceeds byte limit")
	errUploadSourceRead    = errors.New("slack: cannot read complete upload source")
	errUploadSourceWrite   = errors.New("slack: cannot copy complete upload source")
	errUploadSourceClose   = errors.New("slack: cannot close upload source")
)

type uploadSource interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

func openUploadSource(path string) (uploadSource, error) {
	// Nonblocking open prevents a substituted FIFO from hanging before Stat.
	// Refuse final-component symlinks; callers retain path authorization.
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

// copyUploadSource copies one already-authorized outgoing local file. expected
// is its preflight length; limit is an explicit per-file bound (0: no limit).
// A changed length is refused even when it would fit the limit. At most expected
// bytes reach dst, followed by a one-byte source-only probe to detect growth.
// Neither success nor partial output is proof of service delivery. The caller
// must discard downstream partial output on error. Source bytes, names and
// permissions are never changed, and dst remains caller-owned.
//
// Cancellation is checked around synchronous I/O; injected readers/writers must
// return for cancellation to be observed. This does not impose an I/O deadline
// or promise a snapshot against same-length concurrent edits.
func copyUploadSource(ctx context.Context, dst io.Writer, path string, expected, limit int64) error {
	return copyUploadSourceWithOpen(ctx, dst, path, expected, limit, openUploadSource)
}

func copyUploadSourceWithOpen(ctx context.Context, dst io.Writer, path string, expected, limit int64, open func(string) (uploadSource, error)) (result error) {
	if expected < 0 || limit < 0 {
		return errUploadSourceInput
	}
	if limit > 0 && expected > limit {
		return errUploadSourceLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	src, err := open(path)
	if err != nil {
		return errUploadSourceOpen
	}
	defer func() {
		if err := src.Close(); err != nil && result == nil {
			result = errUploadSourceClose
		}
	}()
	st, err := src.Stat()
	if err != nil {
		return errUploadSourceRead
	}
	if !st.Mode().IsRegular() {
		return errUploadSourceRegular
	}
	if st.Size() != expected {
		return errUploadSourceChanged
	}
	var buf [32 * 1024]byte
	remaining := expected
	emptyReads := 0
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := int64(len(buf))
		if remaining < want {
			want = remaining
		}
		n, readErr := src.Read(buf[:int(want)])
		if err := ctx.Err(); err != nil {
			return err
		}
		if n < 0 || int64(n) > want {
			return errUploadSourceRead
		}
		if n > 0 {
			emptyReads = 0
			written, writeErr := dst.Write(buf[:n])
			if err := ctx.Err(); err != nil {
				return err
			}
			if writeErr != nil || written != n {
				return errUploadSourceWrite
			}
			remaining -= int64(n)
		} else {
			emptyReads++
			if emptyReads >= 100 {
				return errUploadSourceRead
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				if remaining == 0 {
					return nil
				}
				return errUploadSourceChanged
			}
			return errUploadSourceRead
		}
	}
	// No limit+1 arithmetic: limit and expected can both be MaxInt64.
	for range 100 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := src.Read(buf[:1])
		if err := ctx.Err(); err != nil {
			return err
		}
		if n < 0 || n > 1 {
			return errUploadSourceRead
		}
		if n > 0 {
			if limit > 0 && expected == limit {
				return errUploadSourceLimit
			}
			return errUploadSourceChanged
		}
		if readErr != nil {
			if readErr == io.EOF {
				return nil
			}
			return errUploadSourceRead
		}
	}
	return errUploadSourceRead
}
