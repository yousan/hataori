package slack

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type sourceWriterFunc func([]byte) (int, error)

func (f sourceWriterFunc) Write(p []byte) (int, error) { return f(p) }

type trackedUploadSource struct {
	*os.File
	stat     func() (os.FileInfo, error)
	read     func([]byte) (int, error)
	closeErr error
	closes   int
}

func (s *trackedUploadSource) Stat() (os.FileInfo, error) {
	if s.stat != nil {
		return s.stat()
	}
	return s.File.Stat()
}
func (s *trackedUploadSource) Read(p []byte) (int, error) {
	if s.read != nil {
		return s.read(p)
	}
	return s.File.Read(p)
}
func (s *trackedUploadSource) Close() error {
	s.closes++
	err := s.File.Close()
	if s.closeErr != nil {
		return s.closeErr
	}
	return err
}

// Fresh local fixtures and injected I/O failures; no service/agent payloads.
func TestUploadSource(t *testing.T) {
	privateErr := errors.New("private downstream diagnostic")
	for _, tt := range []struct {
		name, content   string
		expected, limit int64
		fault           string
		want            error
	}{
		{"empty", "", 0, 4, "", nil},
		{"empty no byte limit", "", 0, 0, "", nil},
		{"exact", "data", 4, 4, "", nil},
		{"under", "data", 4, 5, "", nil},
		{"no byte limit", "data", 4, 0, "", nil},
		{"over", "data!", 5, 4, "", errUploadSourceLimit},
		{"negative expected", "data", -1, 4, "", errUploadSourceInput},
		{"negative limit", "data", 4, -1, "", errUploadSourceInput},
		{"max limit", "data", 4, math.MaxInt64, "", nil},
		{"changed before open", "data!", 4, 4, "", errUploadSourceChanged},
		{"growth over limit", "data", 4, 4, "grow", errUploadSourceLimit},
		{"growth within limit", "data", 4, 8, "grow", errUploadSourceChanged},
		{"growth no limit", "data", 4, 0, "grow", errUploadSourceChanged},
		{"empty grows", "", 0, 4, "grow", errUploadSourceChanged},
		{"short read", "data", 4, 4, "shrink", errUploadSourceChanged},
		{"stat fails", "data", 4, 4, "stat", errUploadSourceRead},
		{"read fails", "data", 4, 4, "read", errUploadSourceRead},
		{"data and read failure", "data", 4, 4, "data error", errUploadSourceRead},
		{"data and EOF", "data", 4, 4, "data EOF", nil},
		{"probe fails", "data", 4, 4, "probe", errUploadSourceRead},
		{"reader stalls", "data", 4, 4, "stall", errUploadSourceRead},
		{"probe stalls", "", 0, 4, "stall", errUploadSourceRead},
		{"write fails", "data", 4, 4, "write", errUploadSourceWrite},
		{"short write", "data", 4, 4, "short write", errUploadSourceWrite},
		{"close fails", "data", 4, 4, "close", errUploadSourceClose},
		{"cancel before open", "data", 4, 4, "cancel before", context.Canceled},
		{"cancel after read", "data", 4, 4, "cancel read", context.Canceled},
		{"cancel after write", "data", 4, 4, "cancel write", context.Canceled},
		{"cancel probe", "data", 4, 4, "cancel probe", context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "source.bin")
			sentinel := filepath.Join(dir, "unrelated.bin")
			original := []byte(tt.content)
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.fault == "cancel before" {
				cancel()
			}
			var tracked *trackedUploadSource
			opens := 0
			readBytes := 0
			open := func(p string) (uploadSource, error) {
				opens++
				raw, err := openUploadSource(p)
				if err != nil {
					return nil, err
				}
				tracked = &trackedUploadSource{File: raw.(*os.File)}
				tracked.stat = func() (os.FileInfo, error) {
					st, err := tracked.File.Stat()
					if err != nil {
						return nil, err
					}
					switch tt.fault {
					case "stat":
						return nil, privateErr
					case "grow":
						original = append(original, '!')
						if err := os.WriteFile(path, original, 0600); err != nil {
							t.Fatal(err)
						}
					case "shrink":
						original = original[:2]
						if err := os.WriteFile(path, original, 0600); err != nil {
							t.Fatal(err)
						}
					}
					return st, nil
				}
				tracked.read = func(p []byte) (int, error) {
					if tt.fault == "stall" {
						return 0, nil
					}
					if tt.fault == "read" || (tt.fault == "probe" && readBytes >= int(tt.expected)) {
						return 0, privateErr
					}
					n, err := tracked.File.Read(p)
					if tt.fault == "cancel read" || (tt.fault == "cancel probe" && readBytes >= int(tt.expected)) {
						cancel()
					}
					readBytes += n
					if tt.fault == "data error" {
						return n, privateErr
					}
					if tt.fault == "data EOF" {
						return n, io.EOF
					}
					return n, err
				}
				if tt.fault == "close" {
					tracked.closeErr = privateErr
				}
				return tracked, nil
			}
			var dst bytes.Buffer
			writer := sourceWriterFunc(func(p []byte) (int, error) {
				if tt.fault == "write" {
					return 0, privateErr
				}
				if tt.fault == "short write" {
					return 0, nil
				}
				n, err := dst.Write(p)
				if tt.fault == "cancel write" {
					cancel()
				}
				return n, err
			})
			err := copyUploadSourceWithOpen(ctx, writer, path, tt.expected, tt.limit, open)
			if !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
			if err != nil && (strings.Contains(err.Error(), path) || strings.Contains(err.Error(), privateErr.Error())) {
				t.Fatalf("leaked source or downstream detail: %v", err)
			}
			if tt.want == nil && dst.String() != tt.content {
				t.Errorf("incomplete content %q", dst.String())
			}
			if tt.expected >= 0 && int64(dst.Len()) > tt.expected {
				t.Fatalf("copied beyond expected size: %d", dst.Len())
			}
			if tt.limit > 0 && int64(dst.Len()) > tt.limit {
				t.Fatalf("copied beyond byte limit: %d", dst.Len())
			}
			if tt.expected >= 0 && int64(readBytes) > tt.expected+1 {
				t.Fatalf("read beyond bound plus probe: %d", readBytes)
			}
			if tracked != nil {
				if tracked.closes != 1 {
					t.Fatalf("close count %d", tracked.closes)
				}
				if _, err := tracked.File.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("owned handle left open: %v", err)
				}
			} else if opens != 0 {
				t.Fatal("unexpected open failure")
			}
			for name, want := range map[string][]byte{path: original, sentinel: []byte("keep")} {
				got, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("source/sentinel changed: %q, %v", got, err)
				}
				st, err := os.Stat(name)
				if err != nil || st.Mode().Perm() != 0600 {
					t.Fatalf("permissions changed: %v", err)
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 2 {
				t.Fatalf("source directory changed: %v", err)
			}
		})
	}
}

func TestUploadSourceRegularReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source")
	if err := os.WriteFile(path, []byte("data"), 0400); err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	if err := copyUploadSource(context.Background(), &dst, path, 4, 4); err != nil {
		t.Fatal(err)
	}
	if dst.String() != "data" {
		t.Fatalf("content %q", dst.String())
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "data" {
		t.Fatalf("source changed: %q, %v", got, err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0400 {
		t.Fatal("permissions changed")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	// expected and limit match the link target's size, so the size check
	// cannot hide why each source is refused.
	for _, tc := range []struct {
		source string
		want   error
	}{
		{dir, errUploadSourceRegular},
		{link, errUploadSourceOpen},
		{fifo, errUploadSourceRegular},
		{filepath.Join(dir, "missing"), errUploadSourceOpen},
	} {
		dst.Reset()
		if err := copyUploadSource(context.Background(), &dst, tc.source, 4, 4); err != tc.want {
			t.Fatalf("%s: got %v, want %v", filepath.Base(tc.source), err, tc.want)
		}
		if dst.Len() != 0 {
			t.Fatalf("%s: wrote refused source", filepath.Base(tc.source))
		}
	}
}

func TestUploadSourceRefusesFinalSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	// expected and limit equal the target's size: only the symlink refusal
	// can stop this copy.
	if err := copyUploadSource(context.Background(), &dst, link, 4, 4); err != errUploadSourceOpen {
		t.Fatalf("got %v, want %v", err, errUploadSourceOpen)
	}
	if dst.Len() != 0 {
		t.Fatalf("wrote %q from a symlink", dst.String())
	}
}

func TestUploadSourceOpenFailure(t *testing.T) {
	err := copyUploadSourceWithOpen(context.Background(), io.Discard, "private source", 0, 0, func(string) (uploadSource, error) {
		return nil, errors.New("private open failure")
	})
	if err != errUploadSourceOpen {
		t.Fatalf("got %v", err)
	}
}

func TestUploadSourceMultipleChunks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large")
	data := bytes.Repeat([]byte("x"), 65537)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	if err := copyUploadSource(context.Background(), &dst, path, int64(len(data)), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("chunked content differs")
	}
}
