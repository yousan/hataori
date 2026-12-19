package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// These tests end a disposable publisher process at a delivery boundary and
// read its disposable store again from the parent. As in the composition
// tests, the source facts are synthetic normalized values and fetch and
// publish are instrumented fakes that expose nothing to an agent. A pass
// proves only that a durable mark outlives the process that made it, not a
// real adapter's read-only capability, cross-call fetch or delivery
// deduplication, nor the parent issue's acceptance.

const (
	attachmentExitPhaseEnv   = "HATAORI_ATTACHMENT_EXIT_PHASE"
	attachmentExitRootEnv    = "HATAORI_ATTACHMENT_EXIT_ROOT"
	attachmentExitPrivateEnv = "HATAORI_ATTACHMENT_EXIT_PRIVATE"
	attachmentExitRecordsEnv = "HATAORI_ATTACHMENT_EXIT_RECORDS"

	// The production order: mark, check, publish. The publisher records what
	// it observed and the process exits before Publish returns.
	attachmentExitAfterMark = "after-mark"
	// The process exits inside the mark transaction, before it commits.
	attachmentExitBeforeCommit = "before-commit"
	// The negative control: the delivery's mark step does nothing and the
	// same mark transaction runs only after publication returns.
	attachmentExitMarkAfterPublish = "mark-after-publish"

	// Exit codes only the injected boundaries use, distinct from a test
	// binary's pass (0), failure (1) and EndWithTest (2) exits.
	attachmentExitPublished   = 41
	attachmentExitUncommitted = 42

	attachmentExitFile = "picture"
)

// attachmentExitRecord is what the publication callback observed, written
// before the process exits. Observed is read through an independent
// read-only connection.
type attachmentExitRecord struct {
	Target   AttachmentDeliveryTarget
	File     control.InputFile
	Observed []control.OutsideText
}

func writeAttachmentExitRecord(t *testing.T, dir, name string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// TestAttachmentPublisherExitChild runs only in the disposable publisher
// process. It never returns normally: it ends at its phase's boundary with
// os.Exit, so no deferred call or test cleanup runs, and the store is never
// closed.
func TestAttachmentPublisherExitChild(t *testing.T) {
	phase := os.Getenv(attachmentExitPhaseEnv)
	if phase == "" {
		t.Skip("only runs as the disposable publisher process")
	}
	switch phase {
	case attachmentExitAfterMark, attachmentExitBeforeCommit, attachmentExitMarkAfterPublish:
	default:
		t.Fatalf("unknown phase %q", phase)
	}
	records := os.Getenv(attachmentExitRecordsEnv)
	ctx := context.Background()
	st, err := store.Open(ctx, os.Getenv(attachmentExitRootEnv))
	if err != nil {
		t.Fatal(err)
	}
	r := &compositionRig{t: t, root: os.Getenv(attachmentExitRootEnv), st: st, private: os.Getenv(attachmentExitPrivateEnv),
		target: AttachmentDeliveryTarget{Scope: "c1", Thread: 1, Session: 2, Conversation: compositionPath}}
	r.current = []AttachmentDeliveryState{{Target: r.target, ReadOnly: true}}

	source := compositionSource("m1", attachmentCurrent, compositionPerson, attachmentExitFile)
	admitted := planAttachmentAdmission([]attachmentSource{source})
	if len(admitted) != 1 || admitted[0].Reason != "" || !admitted[0].RequiresOutsideMark {
		t.Fatalf("expected one authorized file requiring a mark, got %+v", admitted)
	}
	file := r.fetch(source.FileIDs[admitted[0].FileIndex])
	mark := compositionMark(source, attachmentExitFile)

	commit := func(ctx context.Context, target AttachmentDeliveryTarget) error {
		return st.Update(ctx, func(tx *store.Tx) error {
			if err := store.MarkConversation(ctx, tx, target.Thread, target.Conversation, []control.OutsideText{mark}); err != nil {
				return err
			}
			if phase == attachmentExitBeforeCommit {
				os.Exit(attachmentExitUncommitted)
			}
			return nil
		})
	}
	cb := AttachmentDeliveryCallbacks{
		Current: r.currentState,
		Mark:    commit,
		Publish: func(_ context.Context, target AttachmentDeliveryTarget, file control.InputFile) error {
			writeAttachmentExitRecord(t, records, "published",
				attachmentExitRecord{Target: target, File: file, Observed: r.committedMarks()})
			os.Exit(attachmentExitPublished)
			return nil
		},
	}
	if phase == attachmentExitMarkAfterPublish {
		cb.Mark = func(context.Context, AttachmentDeliveryTarget) error { return nil }
	}
	err = DeliverResolvedAttachment(ctx, r.target,
		ResolvedAttachmentDelivery{Target: r.target, File: file, Authorized: true, Verified: true}, cb)
	if phase == attachmentExitMarkAfterPublish && err == nil {
		err = commit(ctx, r.target)
	}
	writeAttachmentExitRecord(t, records, "returned", fmt.Sprint(err))
	t.Fatalf("delivery returned %v instead of ending at its %s boundary", err, phase)
}

// attachmentObservedBeforeExit is the observed-before-exit assertion: the
// publisher that ended the process saw exactly want committed for target.
func attachmentObservedBeforeExit(records string, target AttachmentDeliveryTarget, path string, want control.OutsideText) error {
	raw, err := os.ReadFile(filepath.Join(records, "published"))
	if err != nil {
		return fmt.Errorf("no publication was observed: %w", err)
	}
	var rec attachmentExitRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return err
	}
	if rec.Target != target || rec.File.Name != attachmentExitFile || rec.File.Path != path {
		return fmt.Errorf("published %+v to %+v", rec.File, rec.Target)
	}
	if !slices.Equal(rec.Observed, []control.OutsideText{want}) {
		return fmt.Errorf("publisher observed committed marks %v, want %v", rec.Observed, want)
	}
	return nil
}

func TestAttachmentPublisherExitRetainsMark(t *testing.T) {
	want := compositionMark(compositionSource("m1", attachmentCurrent, compositionPerson), attachmentExitFile)
	earlier := control.OutsideText{Kind: "file", ID: "earlier-sentinel"}
	cases := []struct {
		phase     string
		exit      int
		published bool
		marks     []control.OutsideText
	}{
		{attachmentExitAfterMark, attachmentExitPublished, true, []control.OutsideText{want}},
		{attachmentExitBeforeCommit, attachmentExitUncommitted, false, nil},
		{attachmentExitMarkAfterPublish, attachmentExitPublished, true, nil},
	}
	for _, c := range cases {
		t.Run(c.phase, func(t *testing.T) {
			r := newCompositionRig(t)
			ctx := context.Background()
			// Another thread's conversation, and an earlier conversation of
			// this thread that already carries a mark.
			for _, q := range []string{
				`INSERT INTO threads (id, scope, key, title, started_by, state, confined, kind, created_at, updated_at)
					VALUES (3, 'c1', 'k3', 'other', 'owner', 'idle', 1, 'ordinary', 0, 0)`,
				`INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at)
					VALUES (4, 3, 'fake', 'idle', 'other-conversation', 0, 0)`,
			} {
				if _, err := r.st.DB.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			if err := r.st.Update(ctx, func(tx *store.Tx) error {
				return store.MarkConversation(ctx, tx, r.target.Thread, "earlier-conversation", []control.OutsideText{earlier})
			}); err != nil {
				t.Fatal(err)
			}
			// The attachment's private source bytes and unrelated sentinels.
			files := map[string][]byte{
				filepath.Join(r.private, attachmentExitFile): []byte("private attachment bytes\x00\xff"),
				filepath.Join(r.private, "unrelated"):        []byte("unrelated private sentinel"),
				filepath.Join(r.root, "sentinel"):            []byte("unrelated root sentinel"),
			}
			for path, b := range files {
				if err := os.WriteFile(path, b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.st.Close(); err != nil {
				t.Fatal(err)
			}

			records := t.TempDir()
			runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			cmd := osexec.CommandContext(runCtx, os.Args[0], "-test.run=^TestAttachmentPublisherExitChild$", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), attachmentExitPhaseEnv+"="+c.phase, attachmentExitRootEnv+"="+r.root,
				attachmentExitPrivateEnv+"="+r.private, attachmentExitRecordsEnv+"="+records, "TMPDIR="+t.TempDir())
			cmd.WaitDelay = 5 * time.Second
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			err := cmd.Run()
			var exit *osexec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != c.exit {
				t.Fatalf("publisher process ended with %v, want exit %d; output:\n%s", err, c.exit, output.String())
			}

			// Nothing claims delivery: Publish never returned, and neither
			// the committed mark nor the exit is read as one.
			if _, err := os.Stat(filepath.Join(records, "returned")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("delivery returned to its caller: %v", err)
			}
			observed := attachmentObservedBeforeExit(records, r.target, filepath.Join(r.private, attachmentExitFile), want)
			switch {
			case c.phase == attachmentExitAfterMark && observed != nil:
				t.Fatalf("observed before exit: %v", observed)
			case c.phase == attachmentExitMarkAfterPublish && observed == nil:
				t.Fatal("the control marking after publication passed the observed-before-exit assertion")
			}
			if _, err := os.Stat(filepath.Join(records, "published")); c.published != (err == nil) {
				t.Fatalf("publication callback reached %v, want %v (%v)", err == nil, c.published, err)
			}

			st, err := store.Open(ctx, r.root)
			if err != nil {
				t.Fatal(err)
			}
			r.st = st
			if got, err := store.ConversationMarks(ctx, st.DB, r.target.Thread, r.target.Conversation); err != nil || !slices.Equal(got, c.marks) {
				t.Fatalf("after reopening, conversation marks %v, %v; want %v", got, err, c.marks)
			}
			if got, err := store.ConversationMarks(ctx, st.DB, r.target.Thread, "earlier-conversation"); err != nil || !slices.Equal(got, []control.OutsideText{earlier}) {
				t.Fatalf("earlier conversation's marks %v, %v", got, err)
			}
			for _, other := range []struct {
				thread control.ThreadID
				key    string
			}{{r.target.Thread, ""}, {r.target.Thread, "other-conversation"}, {3, "other-conversation"}, {3, compositionPath}} {
				if got, err := store.ConversationMarks(ctx, st.DB, other.thread, other.key); err != nil || len(got) != 0 {
					t.Fatalf("thread %d conversation %q marked: %v, %v", other.thread, other.key, got, err)
				}
			}
			for path, b := range files {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, b) {
					t.Fatalf("%s changed: %q, %v", path, got, err)
				}
			}
		})
	}
}
