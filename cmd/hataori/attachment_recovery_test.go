package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

type recoveryAttachmentDriver struct {
	*fakesurface.Driver
	calls atomic.Int32
}

func (d *recoveryAttachmentDriver) OpenAttachment(_ context.Context, address string) (io.ReadCloser, error) {
	if address != "service-listed-file" {
		return nil, fmt.Errorf("unexpected attachment reference")
	}
	d.calls.Add(1)
	return io.NopCloser(strings.NewReader("recovered attachment")), nil
}

type attachmentRecoveryLaunch struct {
	core.Runner
	ready   *atomic.Bool
	started chan struct{}
	once    sync.Once
	launch  core.Launch
	early   bool
}

func (r *attachmentRecoveryLaunch) Start(_ context.Context, l core.Launch) error {
	r.once.Do(func() {
		r.launch, r.early = l, !r.ready.Load()
		close(r.started)
	})
	return nil
}

// Recovery uses the real daemon initialization and attachment resolver, with
// a recorded accepted input and a recording runner that starts no process.
func TestDaemonAttachmentRecoveryWaitsForDrivers(t *testing.T) {
	r := newChatRoot(t, nil)
	d := &recoveryAttachmentDriver{Driver: r.driver}
	drivers.Store(r.root, d)
	var ready atomic.Bool
	capture := &attachmentRecoveryLaunch{ready: &ready, started: make(chan struct{})}
	seeded := make(chan error, 1)
	dir := t.TempDir()
	coreHook = func(c *core.Core) {
		capture.Runner, c.Runner = c.Runner, capture
		principal := c.People.Owner()
		first, _ := json.Marshal(core.FirstInput{AcceptedOperation: control.OpStart,
			Principal: control.Principal(principal), From: people.Join(fakeSurface, e2eOwner),
			Key: "attachment-recovery", Text: "examine", Dir: dir,
			Attachments: []control.IncomingFile{{Name: "input.txt", URL: "service-listed-file"}}})
		seeded <- c.Store.Update(context.Background(), func(tx *store.Tx) error {
			if _, err := tx.Exec(`INSERT INTO threads(id,scope,key,repo,workspace,started_by,state,created_at,updated_at,machine) VALUES(1,'c1','attachment-recovery','unused',?,?,'creating',1,1,'local')`, dir, principal); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO sessions(id,thread_id,agent,state,first_input,launch,created_at,updated_at) VALUES(1,1,'fake','creating',?,1,1,1)`, string(first))
			return err
		})
	}
	frontEndHook = func(*chat.FrontEnd) {
		// Give an incorrectly early recovery a bounded chance to reach its
		// recording runner while driver initialization is deliberately held.
		select {
		case <-capture.started:
		case <-time.After(250 * time.Millisecond):
		}
		ready.Store(true)
	}
	t.Cleanup(func() { coreHook, frontEndHook = nil, nil })
	startDaemon(t, r.root)
	if err := <-seeded; err != nil {
		t.Fatal(err)
	}
	select {
	case <-capture.started:
	case <-time.After(5 * time.Second):
		t.Fatal("accepted input was not recovered")
	}
	if capture.early {
		t.Fatal("recovery ran before driver initialization completed")
	}
	files := capture.launch.Input.Files
	if len(files) != 1 || files[0].Path == "" || files[0].Reason != "" || d.calls.Load() != 1 {
		t.Fatalf("recovered input lost its attachment: %+v; fetches=%d", files, d.calls.Load())
	}
	if filepath.Dir(files[0].Path) != filepath.Join(r.root, "state", "sessions", "1", "attachments") {
		t.Fatal("copy is outside its session attachment directory")
	}
	if b, err := os.ReadFile(files[0].Path); err != nil || string(b) != "recovered attachment" {
		t.Fatalf("recovered copy differs: %q %v", b, err)
	}
}
