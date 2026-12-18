package supervisor

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// This composes the merged, unwired admission and delivery helpers with
// synthetic normalized authority/read-only facts. Publication only reads a
// disposable private file; it proves neither real adapter confinement nor
// global delivery deduplication or the parent runtime integration.
func TestAttachmentConcurrentPublication(t *testing.T) {
	for _, leader := range []int{0, 1} {
		for _, rollback := range []bool{false, true} {
			t.Run(fmt.Sprintf("leader=%d/rollback=%t", leader, rollback), func(t *testing.T) {
				testAttachmentConcurrentPublication(t, leader, rollback)
			})
		}
	}
}

type concurrentAttachment struct {
	target AttachmentDeliveryTarget
	source attachmentSource
	file   control.InputFile
	mark   control.OutsideText
	body   []byte
}

// Each observation opens its own read-only SQLite connection. In particular,
// the leader's publisher runs while the follower's mark is still uncommitted.
func concurrentAttachmentMarks(ctx context.Context, root string, target AttachmentDeliveryTarget) ([]control.OutsideText, error) {
	path := filepath.Join(root, store.File)
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return store.ConversationMarks(ctx, db, target.Thread, target.Conversation)
}

func testAttachmentConcurrentPublication(t *testing.T, leader int, rollback bool) {
	t.Helper()
	r := newCompositionRig(t)
	targets := []AttachmentDeliveryTarget{
		r.target,
		{Scope: "c2", Thread: 3, Session: 4, Conversation: "second-conversation"},
		{Scope: "c3", Thread: 5, Session: 6, Conversation: "untouched-conversation"},
	}
	for _, target := range targets[1:] {
		if _, err := r.st.DB.Exec(`INSERT INTO threads
			(id, scope, key, title, started_by, state, confined, kind, created_at, updated_at)
			VALUES (?, ?, 'key', 'concurrent', 'owner', 'idle', 1, 'ordinary', 0, 0)`,
			target.Thread, target.Scope); err != nil {
			t.Fatal(err)
		}
		if _, err := r.st.DB.Exec(`INSERT INTO sessions
			(id, thread_id, agent, state, outside_key, created_at, updated_at)
			VALUES (?, ?, 'fake', 'idle', ?, 0, 0)`, target.Session, target.Thread, target.Conversation); err != nil {
			t.Fatal(err)
		}
	}

	var deliveries [2]concurrentAttachment
	originals := make(map[string][]byte)
	for i := range deliveries {
		name := fmt.Sprintf("file-%d", i)
		source := compositionSource(fmt.Sprintf("message-%d", i), attachmentCurrent, compositionPerson, name)
		source.ID.Account = fmt.Sprintf("account-%d", i)
		source.ID.Message.Conv.Channel = targets[i].Scope
		source.ID.Message.Conv.Thread = targets[i].Conversation
		file := control.InputFile{Name: name, Path: filepath.Join(t.TempDir(), name)}
		body := []byte(fmt.Sprintf("synthetic private body for session %d\x00", targets[i].Session))
		if err := os.WriteFile(file.Path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		originals[file.Path] = body
		deliveries[i] = concurrentAttachment{targets[i], source, file, compositionMark(source, name), body}
	}
	sentinel := filepath.Join(r.private, "unrelated-sentinel")
	originals[sentinel] = []byte("unrelated sentinel\x00\xff\n")
	if err := os.WriteFile(sentinel, originals[sentinel], 0o600); err != nil {
		t.Fatal(err)
	}
	assertIntact := func() {
		t.Helper()
		for path, want := range originals {
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("source/sentinel changed: %q: %q, %v", path, got, err)
			}
		}
	}
	t.Cleanup(assertIntact)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); workers.Wait() })
	wait := func(ch <-chan struct{}) error {
		select {
		case <-ch:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	entered := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	leaderCommitted := make(chan struct{})
	followerWritten := make(chan struct{})
	leaderObserved := make(chan struct{})
	refused := errors.New("synthetic follower transaction rollback")
	type result struct {
		index     int
		err       error
		published int
		notice    string
	}
	results := make(chan result, 2)
	for i, delivery := range deliveries {
		workers.Add(1)
		go func() {
			defer workers.Done()
			res := result{index: i}
			defer func() { results <- res }()
			admitted := planAttachmentAdmission([]attachmentSource{delivery.source})
			if len(admitted) != 1 || admitted[0].Reason != "" || !admitted[0].RequiresOutsideMark ||
				admitted[0].SourceIndex != 0 || admitted[0].FileIndex != 0 {
				res.err = fmt.Errorf("normalized source not admitted: %+v", admitted)
				return
			}
			res.err = DeliverResolvedAttachment(ctx, delivery.target,
				ResolvedAttachmentDelivery{Target: delivery.target, File: delivery.file, Authorized: true, Verified: true},
				AttachmentDeliveryCallbacks{
					Current: func(context.Context) (AttachmentDeliveryState, error) {
						return AttachmentDeliveryState{Target: delivery.target, ReadOnly: true}, nil
					},
					Mark: func(ctx context.Context, target AttachmentDeliveryTarget) error {
						close(entered[i])
						// Both deliveries must reach Mark before either can commit.
						if err := wait(entered[1-i]); err != nil {
							return err
						}
						if i != leader {
							if err := wait(leaderCommitted); err != nil {
								return err
							}
						}
						err := r.st.Update(ctx, func(tx *store.Tx) error {
							if err := store.MarkConversation(ctx, tx, target.Thread, target.Conversation, []control.OutsideText{delivery.mark}); err != nil {
								return err
							}
							if i != leader {
								close(followerWritten)
								if err := wait(leaderObserved); err != nil {
									return err
								}
								if rollback {
									return refused
								}
							}
							return nil
						})
						if i == leader && err == nil {
							close(leaderCommitted)
						}
						return err
					},
					Publish: func(ctx context.Context, target AttachmentDeliveryTarget, file control.InputFile) error {
						res.published++
						if i == leader {
							defer close(leaderObserved)
						}
						if target != delivery.target || file != delivery.file {
							return fmt.Errorf("cross-session publication: target %+v, file %+v", target, file)
						}
						marks, err := concurrentAttachmentMarks(ctx, r.root, target)
						if err != nil || !slices.Equal(marks, []control.OutsideText{delivery.mark}) {
							return fmt.Errorf("publisher %d lacks its own durable source mark: %v, %v", i, marks, err)
						}
						if i == leader {
							if err := wait(followerWritten); err != nil {
								return err
							}
							other, err := concurrentAttachmentMarks(ctx, r.root, deliveries[1-i].target)
							if err != nil || len(other) != 0 {
								return fmt.Errorf("uncommitted follower mark visible: %v, %v", other, err)
							}
						}
						third, err := concurrentAttachmentMarks(ctx, r.root, targets[2])
						if err != nil || len(third) != 0 {
							return fmt.Errorf("unrelated conversation marked: %v, %v", third, err)
						}
						body, err := os.ReadFile(file.Path)
						if err != nil || !bytes.Equal(body, delivery.body) {
							return fmt.Errorf("cross-session body: %q, %v", body, err)
						}
						res.notice, err = buildAttachmentNotice([]control.InputFile{file}, func(s string) (string, error) { return strconv.Quote(s), nil })
						return err
					},
				})
		}()
	}
	for range deliveries {
		var res result
		select {
		case res = <-results:
		case <-ctx.Done():
			t.Fatal("publication barriers did not complete:", ctx.Err())
		}
		delivery := deliveries[res.index]
		if rollback && res.index != leader {
			if !errors.Is(res.err, ErrAttachmentDeliveryMark) || res.published != 0 || res.notice != "" {
				t.Errorf("failed mark published: %+v", res)
			}
		} else {
			if res.err != nil || res.published != 1 || !strings.Contains(res.notice, strconv.Quote(delivery.file.Path)) {
				t.Errorf("delivery %d: published=%d, notice=%q, err=%v", res.index, res.published, res.notice, res.err)
			}
			other := deliveries[1-res.index]
			// The printable body prefix also catches an escaped NUL in a notice.
			for _, private := range []string{other.file.Path, other.file.Name, other.mark.ID, strings.TrimSuffix(string(other.body), "\x00")} {
				if strings.Contains(res.notice, private) {
					t.Errorf("delivery %d notice leaked another session's input: %q", res.index, res.notice)
				}
			}
		}
	}
	workers.Wait()
	assertIntact()
	r.reopen()
	for i, target := range targets {
		var want []control.OutsideText
		if i < len(deliveries) && (!rollback || i == leader) {
			want = []control.OutsideText{deliveries[i].mark}
		}
		marks, err := concurrentAttachmentMarks(ctx, r.root, target)
		if err != nil || !slices.Equal(marks, want) {
			t.Errorf("reopened conversation %d: marks %v, want %v, err=%v", i, marks, want, err)
		}
		current, err := store.CurrentMarks(ctx, r.st.DB, target.Thread)
		if err != nil || !slices.Equal(current, want) {
			t.Errorf("reopened session %d: marks %v, want %v, err=%v", target.Session, current, want, err)
		}
	}
	assertIntact()
}
