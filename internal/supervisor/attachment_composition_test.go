package supervisor

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// These tests compose the unwired admission planner, delivery barrier and
// notice builder the way a future caller would, over the real disposable
// store. The source facts are synthetic normalized values, not captured
// service output; fetch and publish are instrumented fakes that expose
// nothing. A pass proves only this composed offline boundary: not a real
// adapter's read-only capability, restart or cross-call fetch deduplication,
// nor the parent issue's acceptance.

const compositionPath = "conversation-under-test"

// compositionRig is one confined conversation with its store. Current returns
// state for each check in order, then the last entry for any further check.
type compositionRig struct {
	t       *testing.T
	root    string
	st      *store.Store
	target  AttachmentDeliveryTarget
	private string

	current   []AttachmentDeliveryState
	checks    int
	markFail  func(context.Context, *store.Tx) error
	publish   func(context.Context, AttachmentDeliveryTarget, control.InputFile) error
	fetched   []string
	published []control.InputFile
}

func newCompositionRig(t *testing.T) *compositionRig {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	r := &compositionRig{t: t, root: root, st: st, private: t.TempDir(),
		target: AttachmentDeliveryTarget{Scope: "c1", Thread: 1, Session: 2, Conversation: compositionPath}}
	t.Cleanup(func() { r.st.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, title, started_by, state, confined, kind, created_at, updated_at)
			VALUES (1, 'c1', 'k1', 'composed', 'owner', 'idle', 1, 'ordinary', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at)
			VALUES (2, 1, 'fake', 'idle', '` + compositionPath + `', 0, 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r.current = []AttachmentDeliveryState{{Target: r.target, ReadOnly: true}}
	return r
}

// compositionMark is the outside-text source recorded for one admitted file.
func compositionMark(source attachmentSource, file string) control.OutsideText {
	id := source.ID
	return control.OutsideText{Kind: "file", ID: strings.Join([]string{
		strconv.Quote(id.Client), strconv.Quote(id.Account), strconv.Quote(id.Message.Conv.Channel),
		strconv.Quote(id.Message.Conv.Thread), strconv.Quote(id.Message.ID),
		strconv.Itoa(id.ForwardNumber), strconv.Quote(file)}, "/")}
}

// committedMarks reads the destination's marks through a separate read-only
// connection, so it sees only what was committed to the database file.
func (r *compositionRig) committedMarks() []control.OutsideText {
	r.t.Helper()
	path := filepath.Join(r.root, store.File)
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro")
	if err != nil {
		r.t.Fatal(err)
	}
	defer db.Close()
	marks, err := store.ConversationMarks(context.Background(), db, r.target.Thread, r.target.Conversation)
	if err != nil {
		r.t.Fatal(err)
	}
	return marks
}

// reopen closes the store and opens it again, as a restarted daemon does.
func (r *compositionRig) reopen() {
	r.t.Helper()
	if err := r.st.Close(); err != nil {
		r.t.Fatal(err)
	}
	st, err := store.Open(context.Background(), r.root)
	if err != nil {
		r.t.Fatal(err)
	}
	r.st = st
}

type compositionResult struct {
	notice string
	errs   []error
}

// compose plans admission, fetches and delivers each admitted file once, and
// builds the notice from the outcomes. Excluded files are neither fetched nor
// published. A failed delivery is reported as skipped and never retried.
func (r *compositionRig) compose(sources []attachmentSource) compositionResult {
	r.t.Helper()
	ctx := context.Background()
	var outcomes []control.InputFile
	var errs []error
	for _, a := range planAttachmentAdmission(sources) {
		source := sources[a.SourceIndex]
		fileID := source.FileIDs[a.FileIndex]
		if a.Reason != "" {
			outcomes = append(outcomes, control.InputFile{Name: fileID, Reason: string(a.Reason)})
			continue
		}
		if !a.RequiresOutsideMark {
			r.t.Fatalf("admitted %d/%d without requiring a mark", a.SourceIndex, a.FileIndex)
		}
		file := r.fetch(fileID)
		mark := compositionMark(source, fileID)
		err := DeliverResolvedAttachment(ctx, r.target,
			ResolvedAttachmentDelivery{Target: r.target, File: file, Authorized: true, Verified: true},
			AttachmentDeliveryCallbacks{
				Current: r.currentState,
				Mark: func(ctx context.Context, target AttachmentDeliveryTarget) error {
					return r.st.Update(ctx, func(tx *store.Tx) error {
						if r.markFail != nil {
							if err := r.markFail(ctx, tx); err != nil {
								return err
							}
						}
						if err := store.MarkConversation(ctx, tx, target.Thread, target.Conversation, []control.OutsideText{mark}); err != nil {
							return err
						}
						return nil
					})
				},
				Publish: func(ctx context.Context, target AttachmentDeliveryTarget, file control.InputFile) error {
					if !slices.Contains(r.committedMarks(), mark) {
						r.t.Errorf("publishing %q before its mark %v was committed", file.Name, mark)
					}
					current, err := store.CurrentMarks(ctx, r.st.DB, target.Thread)
					if err != nil || !slices.Contains(current, mark) {
						r.t.Errorf("publishing %q: current conversation marks %v, %v", file.Name, current, err)
					}
					r.published = append(r.published, file)
					if r.publish != nil {
						return r.publish(ctx, target, file)
					}
					return nil
				},
			})
		errs = append(errs, err)
		if err != nil {
			outcomes = append(outcomes, control.InputFile{Name: file.Name, Reason: "not delivered"})
			continue
		}
		outcomes = append(outcomes, file)
	}
	notice, err := buildAttachmentNotice(outcomes, func(s string) (string, error) { return strconv.Quote(s), nil })
	if err != nil {
		r.t.Fatal(err)
	}
	return compositionResult{notice: notice, errs: errs}
}

// fetch is the instrumented fake fetch: it records the call and resolves the
// file to a private location without creating or exposing anything.
func (r *compositionRig) fetch(fileID string) control.InputFile {
	r.fetched = append(r.fetched, fileID)
	return control.InputFile{Name: fileID, Path: filepath.Join(r.private, fileID)}
}

func (r *compositionRig) currentState(context.Context) (AttachmentDeliveryState, error) {
	i := min(r.checks, len(r.current)-1)
	r.checks++
	return r.current[i], nil
}

func compositionSource(message string, kind attachmentSourceKind, authority attachmentAuthority, files ...string) attachmentSource {
	forward := 0
	if kind == attachmentForward {
		forward = 1
	}
	return attachmentSource{
		ID: attachmentSourceID{Client: "chat", Account: "acct",
			Message:       surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "thread"}, ID: message},
			ForwardNumber: forward},
		Kind: kind, Authority: authority, FileIDs: files}
}

var (
	compositionPerson = attachmentAuthority{Author: attachmentAuthor{Kind: attachmentPerson, ID: "person"},
		MayAct: attachmentYes, TrustedChat: attachmentNo}
	compositionGuest = attachmentAuthority{Author: attachmentAuthor{Kind: attachmentPerson, ID: "guest"},
		MayAct: attachmentNo, TrustedChat: attachmentNo}
)

func (res compositionResult) delivered() bool {
	return strings.Contains(res.notice, "Delivered location")
}

// TestAttachmentCompositionAdmissionFiltersBeforeFetch is the named regression
// for admission filtering: without it, an excluded source would be fetched.
func TestAttachmentCompositionAdmissionFiltersBeforeFetch(t *testing.T) {
	excluded := map[string][]attachmentSource{
		"guest": {compositionSource("m1", attachmentCurrent, compositionGuest, "guest-file")},
		"unknown author": {compositionSource("m1", attachmentCurrent, attachmentAuthority{
			Author: attachmentAuthor{ID: "who"}, MayAct: attachmentYes, TrustedChat: attachmentYes}, "unknown-file")},
		"authorless forward": {compositionSource("m1", attachmentForward, attachmentAuthority{
			MayAct: attachmentYes, TrustedChat: attachmentYes}, "forwarded-file")},
		"conflicting facts": {
			compositionSource("m1", attachmentCurrent, compositionPerson, "conflict-file"),
			compositionSource("m1", attachmentHistory, compositionGuest, "conflict-file")},
	}
	for name, sources := range excluded {
		t.Run(name, func(t *testing.T) {
			r := newCompositionRig(t)
			res := r.compose(sources)
			if len(r.fetched) != 0 || len(r.published) != 0 || r.checks != 0 {
				t.Fatalf("fetched %v, published %v, checks %d", r.fetched, r.published, r.checks)
			}
			if res.delivered() || len(r.committedMarks()) != 0 {
				t.Fatalf("notice %q, marks %v", res.notice, r.committedMarks())
			}
		})
	}

	t.Run("one authorized file once", func(t *testing.T) {
		r := newCompositionRig(t)
		res := r.compose([]attachmentSource{
			compositionSource("m1", attachmentCurrent, compositionPerson, "picture"),
			compositionSource("m1", attachmentHistory, compositionPerson, "picture"),
			compositionSource("m1", attachmentReply, compositionPerson, "picture"),
			compositionSource("m2", attachmentCurrent, compositionGuest, "picture"),
			compositionSource("m3", attachmentForward, attachmentAuthority{MayAct: attachmentYes, TrustedChat: attachmentYes}, "picture"),
		})
		if !slices.Equal(r.fetched, []string{"picture"}) || len(r.published) != 1 || r.published[0].Name != "picture" {
			t.Fatalf("fetched %v, published %v", r.fetched, r.published)
		}
		if strings.Count(res.notice, "Delivered location") != 1 || !strings.Contains(res.notice, strconv.Quote(r.published[0].Path)) {
			t.Fatalf("notice %q", res.notice)
		}
		want := compositionMark(compositionSource("m1", attachmentCurrent, compositionPerson), "picture")
		if marks := r.committedMarks(); !slices.Equal(marks, []control.OutsideText{want}) {
			t.Fatalf("marks %v, want %v", marks, want)
		}
	})
}

// TestAttachmentCompositionMarkDurableBeforePublish is the named regression
// for mark-before-publish: the publisher itself checks, through a separate
// read-only connection, that the exact destination's mark is committed.
func TestAttachmentCompositionMarkDurableBeforePublish(t *testing.T) {
	r := newCompositionRig(t)
	res := r.compose([]attachmentSource{compositionSource("m1", attachmentCurrent, compositionPerson, "picture")})
	if len(r.published) != 1 || res.errs[0] != nil || !res.delivered() {
		t.Fatalf("published %v, errs %v, notice %q", r.published, res.errs, res.notice)
	}
	want := []control.OutsideText{compositionMark(compositionSource("m1", attachmentCurrent, compositionPerson), "picture")}
	r.reopen()
	ctx := context.Background()
	if marks, err := store.ConversationMarks(ctx, r.st.DB, r.target.Thread, r.target.Conversation); err != nil || !slices.Equal(marks, want) {
		t.Fatalf("after reopening: marks %v, %v", marks, err)
	}
	if other, err := store.ConversationMarks(ctx, r.st.DB, r.target.Thread, ""); err != nil || len(other) != 0 {
		t.Fatalf("another conversation of the thread was marked: %v, %v", other, err)
	}
}

func TestAttachmentCompositionFailedMarkPublishesNothing(t *testing.T) {
	failures := map[string]func(context.Context, *store.Tx) error{
		// The database refuses the mark row itself.
		"refused write": func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.ExecContext(ctx, `CREATE TEMP TRIGGER refuse_marks BEFORE INSERT ON conversation_marks
				BEGIN SELECT RAISE(ABORT, 'mark refused'); END`)
			return err
		},
		// The mark is written, but its transaction does not commit.
		"rolled back": func(ctx context.Context, tx *store.Tx) error {
			if err := store.MarkConversation(ctx, tx, 1, compositionPath, []control.OutsideText{{Kind: "file", ID: "rolled-back"}}); err != nil {
				return err
			}
			return errors.New("commit refused")
		},
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			r := newCompositionRig(t)
			r.markFail = fail
			res := r.compose([]attachmentSource{compositionSource("m1", attachmentCurrent, compositionPerson, "picture")})
			if !errors.Is(res.errs[0], ErrAttachmentDeliveryMark) || len(r.published) != 0 || res.delivered() {
				t.Fatalf("err %v, published %v, notice %q", res.errs[0], r.published, res.notice)
			}
			if marks := r.committedMarks(); len(marks) != 0 {
				t.Fatalf("a failed mark left %v", marks)
			}
			if path := filepath.Join(r.private, "picture"); strings.Contains(res.errs[0].Error(), path) || strings.Contains(res.notice, path) {
				t.Fatalf("path exposed: err %v, notice %q", res.errs[0], res.notice)
			}
		})
	}
}

func TestAttachmentCompositionRefusesChangedTargetAfterMark(t *testing.T) {
	changes := map[string]func(target AttachmentDeliveryTarget) AttachmentDeliveryState{
		"target replaced": func(target AttachmentDeliveryTarget) AttachmentDeliveryState {
			target.Conversation = "replacement"
			return AttachmentDeliveryState{Target: target, ReadOnly: true}
		},
		"session replaced": func(target AttachmentDeliveryTarget) AttachmentDeliveryState {
			target.Session++
			return AttachmentDeliveryState{Target: target, ReadOnly: true}
		},
		"capability lost": func(target AttachmentDeliveryTarget) AttachmentDeliveryState {
			return AttachmentDeliveryState{Target: target}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			r := newCompositionRig(t)
			r.current = []AttachmentDeliveryState{{Target: r.target, ReadOnly: true}, change(r.target)}
			res := r.compose([]attachmentSource{compositionSource("m1", attachmentCurrent, compositionPerson, "picture")})
			if !errors.Is(res.errs[0], ErrAttachmentDeliveryFacts) || len(r.published) != 0 || res.delivered() {
				t.Fatalf("err %v, published %v, notice %q", res.errs[0], r.published, res.notice)
			}
			path := filepath.Join(r.private, "picture")
			if strings.Contains(res.errs[0].Error(), path) || strings.Contains(res.notice, path) {
				t.Fatalf("path exposed: err %v, notice %q", res.errs[0], res.notice)
			}
			// The mark committed before the second check stays: it is never cleared.
			want := []control.OutsideText{compositionMark(compositionSource("m1", attachmentCurrent, compositionPerson), "picture")}
			if marks := r.committedMarks(); !slices.Equal(marks, want) {
				t.Fatalf("marks %v, want %v", marks, want)
			}
		})
	}
}

func TestAttachmentCompositionFailedPublisherKeepsMark(t *testing.T) {
	r := newCompositionRig(t)
	refused := errors.New("publisher refused")
	r.publish = func(context.Context, AttachmentDeliveryTarget, control.InputFile) error { return refused }
	res := r.compose([]attachmentSource{compositionSource("m1", attachmentCurrent, compositionPerson, "picture")})
	if !errors.Is(res.errs[0], refused) || res.delivered() {
		t.Fatalf("err %v, notice %q", res.errs[0], res.notice)
	}
	if len(r.fetched) != 1 || len(r.published) != 1 {
		t.Fatalf("retried: fetched %v, published %v", r.fetched, r.published)
	}
	r.reopen()
	want := []control.OutsideText{compositionMark(compositionSource("m1", attachmentCurrent, compositionPerson), "picture")}
	if marks, err := store.ConversationMarks(context.Background(), r.st.DB, r.target.Thread, r.target.Conversation); err != nil || !slices.Equal(marks, want) {
		t.Fatalf("after a failed publish: marks %v, %v", marks, err)
	}
}
