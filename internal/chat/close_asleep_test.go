package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestMessageReopensOnlyAnAgeClosedThread(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		name := "manual"
		if automatic {
			name = "age"
		}
		t.Run(name, func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, th := f.closedIn(t, surface.Conversation{Channel: channel})
			if automatic {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET closed_by_age=1 WHERE id=?`, int64(id)); err != nil {
					t.Fatal(err)
				}
			}
			f.deliver(th, fake.Person("guest-1"), "unauthorized")
			var state string
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM threads WHERE id=?`, id).Scan(&state); err != nil || state != "closed" {
				t.Fatalf("guest changed state=%s, err=%v", state, err)
			}
			in := f.deliver(th, fake.Webhook(hook), "reply resumed")
			f.fe.Message(in)
			var reopened, accepted int
			db := f.fe.Outbox.Store.DB
			if err := db.QueryRow(`SELECT count(*) FROM events WHERE thread_id=? AND kind='reopened'`, id).Scan(&reopened); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT count(*) FROM inbox WHERE key=?`, "send:"+channel+"\x00"+in.Ref.ID).Scan(&accepted); err != nil {
				t.Fatal(err)
			}
			want := 0
			if automatic {
				want = 1
			}
			if reopened != want || accepted != want {
				t.Fatalf("reopened=%d, accepted=%d, want %d each", reopened, accepted, want)
			}
		})
	}
}

func TestAgeClosedThreadCatchesUpMessagesWrittenWhileDown(t *testing.T) {
	f := newFront(t, workspaces{})
	id, th := f.closedIn(t, surface.Conversation{Channel: channel})
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET closed_by_age=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	in := f.driver.Inject(th, fake.Webhook(hook), "reply after restart")
	f.connect(t)
	waitFor(t, "age-closed input caught up", func() bool { return f.storedCursor(th) == in.Cursor })
	var n int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=? AND kind='reopened'`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("reopened=%d, err=%v", n, err)
	}
}

func TestAcceptedMessageDoesNotReopenOnRedelivery(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	th := f.conv(id)
	in := f.deliver(th, fake.Webhook(hook), "accepted once")
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET workspace=? WHERE id=?`, t.TempDir(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET state='closed',closed_by_age=1; UPDATE sessions SET state='closed',spec='{}'`); err != nil {
		t.Fatal(err)
	}
	f.fe.Message(in)
	var n int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=? AND kind='reopened'`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("reopened=%d, err=%v", n, err)
	}
	var state string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM threads WHERE id=?`, id).Scan(&state); err != nil || state != "closed" {
		t.Fatalf("state=%s, err=%v", state, err)
	}
}

type concurrentAgeReopen struct {
	control.API
	reopen func() error
}

func (a concurrentAgeReopen) ReopenByAge(context.Context, control.ThreadID, control.LinkRef) (bool, error) {
	return false, a.reopen()
}

func TestAgeClosedInputSurvivesAnotherCallerReopening(t *testing.T) {
	f := newFront(t, workspaces{})
	id, th := f.closedIn(t, surface.Conversation{Channel: channel})
	f.fe.API = func(caller control.Caller) control.API {
		return concurrentAgeReopen{API: f.core.As(caller), reopen: func() error {
			_, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpReopen}).ReopenThread(context.Background(), id)
			return err
		}}
	}
	in := f.deliver(th, fake.Webhook(hook), "reply concurrent")
	var accepted int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM inbox WHERE key=?`, "send:"+channel+"\x00"+in.Ref.ID).Scan(&accepted); err != nil || accepted != 1 {
		t.Fatalf("accepted=%d, err=%v", accepted, err)
	}
}

func TestAgeReopenRefusalDoesNotBlockCatchUp(t *testing.T) {
	f := newFront(t, workspaces{})
	id, th := f.closedIn(t, surface.Conversation{Channel: channel})
	file := filepath.Join(t.TempDir(), "obstruction")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET closed_by_age=1,workspace=? WHERE id=?`, file, id); err != nil {
		t.Fatal(err)
	}
	in := f.driver.Inject(th, fake.Webhook(hook), "cannot resume here")
	f.fe.catchUp(context.Background(), th)
	if cursor := f.storedCursor(th); cursor != in.Cursor {
		t.Fatalf("cursor=%s, want %s", cursor, in.Cursor)
	}
	var n int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=? AND kind='reopened'`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("reopened=%d, err=%v", n, err)
	}
}

func TestTransientAgeReopenKeepsCatchUpCursor(t *testing.T) {
	for _, code := range []string{"worker_recovery_failed", "changed", "restore_failed", "remake_failed", "unreadable"} {
		t.Run(code, func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, th := f.closedIn(t, surface.Conversation{Channel: channel})
			if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET closed_by_age=1 WHERE id=?`, id); err != nil {
				t.Fatal(err)
			}
			f.fe.API = func(caller control.Caller) control.API {
				return concurrentAgeReopen{API: f.core.As(caller), reopen: func() error {
					return &control.ReopenRefused{Code: code, Reason: "temporarily unavailable"}
				}}
			}
			in := f.driver.Inject(th, fake.Webhook(hook), "retry after recovery")
			f.fe.catchUp(context.Background(), th)
			if cursor := f.storedCursor(th); cursor == in.Cursor {
				t.Fatal("temporary failure consumed input")
			}
			f.fe.API = f.core.As
			f.fe.catchUp(context.Background(), th)
			if cursor := f.storedCursor(th); cursor != in.Cursor {
				t.Fatalf("cursor after recovery=%s want %s", cursor, in.Cursor)
			}
		})
	}
}
