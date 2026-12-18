package supervisor

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// These offline compositions use normalized source/capability facts and fake
// fetch/publish callbacks. Only the disposable mark store is real; this does
// not establish live delivery, adapter confinement or the parent acceptance.
func TestAttachmentCompositionCancelledMark(t *testing.T) {
	for _, phase := range []string{"before mark", "after commit"} {
		t.Run(phase, func(t *testing.T) {
			r := newCompositionRig(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			source := compositionSource("m1", attachmentCurrent, compositionPerson, "picture")
			wantMark := compositionMark(source, "picture")
			marks, publishes := 0, 0
			var results []error
			var delivered []control.InputFile
			for _, admitted := range planAttachmentAdmission([]attachmentSource{source}) {
				if admitted.SourceIndex != 0 || admitted.FileIndex != 0 || admitted.Reason != "" || !admitted.RequiresOutsideMark {
					t.Fatalf("expected one authorized file requiring a mark, got %+v", admitted)
				}
				file := r.fetch(source.FileIDs[admitted.FileIndex])
				err := DeliverResolvedAttachment(ctx, r.target,
					ResolvedAttachmentDelivery{Target: r.target, File: file, Authorized: true, Verified: true},
					AttachmentDeliveryCallbacks{
						Current: func(ctx context.Context) (AttachmentDeliveryState, error) {
							state, err := r.currentState(ctx)
							if phase == "before mark" {
								cancel()
							}
							return state, err
						},
						Mark: func(ctx context.Context, target AttachmentDeliveryTarget) error {
							marks++
							if target != r.target {
								t.Fatalf("mark target %+v, want %+v", target, r.target)
							}
							if err := r.st.Update(ctx, func(tx *store.Tx) error {
								return store.MarkConversation(ctx, tx, target.Thread, target.Conversation, []control.OutsideText{wantMark})
							}); err != nil {
								t.Fatalf("mark transaction: %v", err)
							}
							// Update has returned successfully: cancellation cannot
							// roll back this committed transaction.
							if phase == "after commit" {
								cancel()
							}
							return nil
						},
						Publish: func(context.Context, AttachmentDeliveryTarget, control.InputFile) error {
							publishes++
							return nil
						},
					})
				results = append(results, err)
				if err == nil {
					delivered = append(delivered, file)
				}
			}
			if len(results) != 1 || !errors.Is(results[0], context.Canceled) || len(delivered) != 0 {
				t.Fatalf("results %v, successful deliveries %v", results, delivered)
			}
			wantMarks := 0
			var want []control.OutsideText
			if phase == "after commit" {
				wantMarks = 1
				want = []control.OutsideText{wantMark}
			}
			if !slices.Equal(r.fetched, []string{"picture"}) || marks != wantMarks || publishes != 0 || r.checks != 1 {
				t.Fatalf("fetches %v, marks %d, publishes %d, checks %d", r.fetched, marks, publishes, r.checks)
			}
			if got := r.committedMarks(); !slices.Equal(got, want) {
				t.Fatalf("committed marks %v, want %v", got, want)
			}

			// Replace the current conversation after cancellation. The original
			// key retains its provenance; the replacement must not inherit it.
			const replacement = "replacement-conversation"
			if _, err := r.st.DB.ExecContext(context.Background(), `UPDATE sessions SET outside_key = ? WHERE id = ?`, replacement, r.target.Session); err != nil {
				t.Fatal(err)
			}
			r.reopen()
			readCtx := context.Background() // the cancelled operation's context cannot read
			if got, err := store.ConversationMarks(readCtx, r.st.DB, r.target.Thread, r.target.Conversation); err != nil || !slices.Equal(got, want) {
				t.Fatalf("original marks after reopen %v, %v; want %v", got, err, want)
			}
			for _, key := range []string{"", "unrelated-conversation", replacement} {
				if got, err := store.ConversationMarks(readCtx, r.st.DB, r.target.Thread, key); err != nil || len(got) != 0 {
					t.Fatalf("other conversation %q marked after reopen: %v, %v", key, got, err)
				}
			}
			if got, err := store.CurrentMarks(readCtx, r.st.DB, r.target.Thread); err != nil || len(got) != 0 {
				t.Fatalf("replacement inherited marks: %v, %v", got, err)
			}
		})
	}
}
