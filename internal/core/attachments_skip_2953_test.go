package core

import (
	"context"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// resolveSkipped drives resolveAttachments for one service reference of
// session sid, with and without a release, and checks the file is skipped
// with exactly reason and code (#2953).
func resolveSkipped(t *testing.T, f *fixture, sid int64, reason, code string) {
	t.Helper()
	for _, send := range []bool{false, true} {
		var done *func(bool)
		if send {
			done = new(func(bool))
		}
		in := control.Input{Text: "examine", Attachments: []control.IncomingFile{{Name: "picture.png", URL: "service-file"}}}
		out, err := f.core.resolveAttachments(context.Background(), sid, "chat", "picture", in, done)
		if err != nil {
			t.Fatalf("send %v: %v", send, err)
		}
		if len(out.Attachments) != 0 || len(out.Files) != 1 {
			t.Fatalf("send %v: %+v", send, out)
		}
		if got := out.Files[0]; got.Name != "picture.png" || got.Path != "" || got.Reason != reason || got.ReasonCode != code {
			t.Fatalf("send %v: %+v, want reason %q code %q", send, got, reason, code)
		}
	}
}

// A confined thread skips its attachments as confined without asking the
// attachment store.
func TestResolveAttachmentsSkipsConfined2953(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "t1"})
	id, sid := f.running(t, "confined")
	choiceExec(t, f, `UPDATE threads SET confined = 1 WHERE id = ?`, id)
	f.core.Attachments = fileResolver(func(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error) {
		t.Error("a confined session's attachments reached the store")
		return nil, nil
	})
	resolveSkipped(t, f, sid, "attachments for confined sessions are not enabled", control.SkipConfined)
}

// A Core with no attachment store skips attachments as storage_unavailable.
func TestResolveAttachmentsSkipsWithoutStore2953(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "t1"})
	_, sid := f.running(t, "no-store")
	f.core.Attachments = nil
	resolveSkipped(t, f, sid, "attachment storage is unavailable", control.SkipStorageUnavailable)
}
