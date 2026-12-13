package supervisor

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// Start resolves scope-relative paths only on this authenticated connection.
// The core never accepts paths or copy references from ordinary socket input.
func (f *filing) Start(ctx context.Context, r control.StartRequest) (control.ThreadID, error) {
	if len(r.Input.ScopeFiles) == 0 {
		return f.API.Start(ctx, r)
	}
	if r.Scope != f.scope || r.Machine != "" && r.Machine != store.LocalMachine {
		return 0, refusal("scope files require a worker in this scope on the local machine")
	}
	in, release, err := f.workerFiles(ctx, r.Key, r.Input)
	if err != nil {
		return 0, err
	}
	defer release()
	r.Machine, r.Input = store.LocalMachine, in
	return f.API.Start(ctx, r)
}

func (f *filing) Send(ctx context.Context, id control.ThreadID, key string, in control.Input, busy control.Busy) error {
	if len(in.ScopeFiles) == 0 {
		return f.API.Send(ctx, id, key, in, busy)
	}
	t, err := f.API.Thread(ctx, id, 0, 0)
	if err != nil {
		return err
	}
	if t.Scope != f.scope || t.Kind != control.KindOrdinary || t.Machine != store.LocalMachine {
		return refusal("scope files require an ordinary worker in this scope on the local machine")
	}
	in, release, err := f.workerFiles(ctx, key, in)
	if err != nil {
		return err
	}
	defer release()
	return f.API.Send(ctx, id, key, in, busy)
}

// workerFiles replaces in's scope files with prepared copies. Release is
// called once the call carrying them returned: from then on only a durable
// input that names them keeps the copies.
func (f *filing) workerFiles(ctx context.Context, key string, in control.Input) (control.Input, func(), error) {
	if f.files.Copies == nil || key == "" || len(in.ScopeFiles) > attachments.CountLimit {
		return control.Input{}, nil, refusal("file copies are unavailable or exceed the 10-file limit")
	}
	dir, err := f.files.dir(ctx, f.scope, f.thread)
	if err != nil {
		return control.Input{}, nil, err
	}
	root, err := f.files.open(dir)
	if err != nil {
		return control.Input{}, nil, err
	}
	defer root.Close()
	var sid int64
	if err := f.files.Store.DB.QueryRowContext(ctx, `SELECT max(id) FROM sessions WHERE thread_id=?`, f.thread).Scan(&sid); err != nil || sid <= 0 {
		return control.Input{}, nil, refusal("the originating session is unavailable")
	}
	files := make([]attachments.LocalFile, 0, len(in.ScopeFiles))
	var total int
	for _, path := range in.ScopeFiles {
		parts, err := filePath(path)
		if err != nil {
			return control.Input{}, nil, err
		}
		if strings.EqualFold(parts[0], DocsDir) || same(root, parts[0], DocsDir) {
			return control.Input{}, nil, refusal("docs files cannot be given to workers")
		}
		data, err := workerFile(root, parts)
		if err != nil {
			return control.Input{}, nil, err
		}
		total += len(data)
		if total > attachments.MessageLimit {
			return control.Input{}, nil, refusal("files exceed the 20 MB input limit")
		}
		files = append(files, attachments.LocalFile{Name: path, Data: data})
	}
	refs, metadata, release, err := f.files.Copies.Prepare(ctx, sid, "scope-files:"+key, files)
	if err != nil {
		return control.Input{}, nil, err
	}
	in.ScopeFiles = nil
	in.Attachments = refs
	var manifest strings.Builder
	for _, file := range metadata {
		fmt.Fprintf(&manifest, "\nAttachment %q: %d bytes, SHA-256 %s.", file.Name, file.Size, file.SHA256)
	}
	// The proposal and input show exactly which immutable bytes are supplied;
	// approval never resolves a mutable scope path again.
	in.Text += manifest.String()
	return in, release, nil
}

func workerFile(root *os.Root, parts []string) ([]byte, error) {
	at, err := root.Open(".")
	if err != nil {
		return nil, refusal("the file directory cannot be verified")
	}
	defer func() { at.Close() }()
	for _, part := range parts[:len(parts)-1] {
		next, err := snapshotOpenAt(at, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return nil, refusal("a file directory is missing or is a link")
		}
		at.Close()
		at = next
	}
	fh, err := snapshotOpenAt(at, parts[len(parts)-1], unix.O_RDONLY, 0)
	if err != nil {
		return nil, refusal("a file is missing, unreadable or a link")
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, refusal("only regular files can be given to workers")
	}
	identity, ok := st.Sys().(*syscall.Stat_t)
	if !ok || identity.Nlink != 1 {
		return nil, refusal("linked files cannot be given to workers")
	}
	if st.Size() > attachments.FileLimit {
		return nil, refusal("a file exceeds the 8 MB limit")
	}
	b, err := io.ReadAll(io.LimitReader(fh, attachments.FileLimit+1))
	end, statErr := fh.Stat()
	if err != nil || statErr != nil || len(b) > attachments.FileLimit || int64(len(b)) != st.Size() || !end.ModTime().Equal(st.ModTime()) || end.Size() != st.Size() {
		return nil, refusal("a file changed while being copied")
	}
	return b, nil
}
