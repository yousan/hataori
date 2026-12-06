package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

func TestActivityOutboxSurvivesStoreReopenWithoutDuplicateOrReplyLoss(t *testing.T) {
	root := t.TempDir()
	conv := surface.Conversation{Channel: "c1", Thread: "a"}
	st := newThread(t, root, map[string][]surface.Conversation{"chat": {conv}})
	dir := t.TempDir()
	if err := retainActivity(dir, "progress.txt", "tool command and actual result"); err != nil {
		t.Fatal(err)
	}
	attachment := Row{Event: 1, Part: activityPart, Conv: conv, Decoration: true, Message: surface.Message{Files: []surface.File{{Name: "progress.txt", Path: filepath.Join(dir, "progress.txt")}}}}
	d := newFlaky()
	o := &Outbox{Store: st, Client: "chat", Driver: d, Retry: time.Millisecond}
	if err := o.Write(context.Background(), attachment); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, root)
	o = &Outbox{Store: st, Client: "chat", Driver: d, Retry: time.Millisecond}
	stop := run(t, o)
	waitFor(t, "persisted attachment delivery", func() bool { _, ok, _ := o.Sent(context.Background(), 1, activityPart); return ok })
	stop()
	st.Close()
	st = openStore(t, root)
	t.Cleanup(func() { st.Close() })
	o = &Outbox{Store: st, Client: "chat", Driver: d, Retry: time.Millisecond, MaxFailures: 2}
	// Re-enqueueing after reconstruction keeps the original row sent.
	if err := o.Write(context.Background(), attachment, row(2, 0, conv, "ordinary reply")); err != nil {
		t.Fatal(err)
	}
	stop = run(t, o)
	waitFor(t, "ordinary reply after restart", func() bool { _, ok, _ := o.Sent(context.Background(), 2, 0); return ok })
	n := 0
	for _, c := range d.Calls(conv) {
		if len(c.Message.Files) > 0 {
			n++
			b, err := os.ReadFile(c.Message.Files[0].Path)
			if err != nil || string(b) != "tool command and actual result" {
				t.Fatalf("lost retained content: %s (%v)", b, err)
			}
		}
	}
	if n != 1 {
		t.Fatalf("attachment sent %d times", n)
	}
	// A failed optional attachment is bounded and releases the next reply.
	d.setFail(func(_ surface.Conversation, m surface.Message) bool { return len(m.Files) > 0 })
	attachment.Event = 3
	if err := o.Write(context.Background(), attachment, row(4, 0, conv, "later reply")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "reply beyond failed activity send", func() bool { _, ok, _ := o.Sent(context.Background(), 4, 0); return ok })
	waitFor(t, "failed attachment settled", func() bool {
		var state string
		err := st.DB.QueryRow(`SELECT state FROM chat_outbox WHERE event=3 AND part=?`, activityPart).Scan(&state)
		return err == nil && state == "dropped"
	})
	stop()
}
