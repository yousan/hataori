package chat

import (
	"context"
	"strings"
	"testing"
)

// An unchecked-CLI notice whose text cannot be rendered queues nothing and
// leaves its key unused, so the same key, told again once the language is
// fixed, queues exactly one notice in the owner's language (#2969).
func TestUncheckedCLINoticeRenderErrorQueuesNothing(t *testing.T) {
	const key = "unchecked-cli:agent-x:2.1.999"
	ctx := context.Background()
	f := newFront(t, workspaces{})
	reportLanguage(f, "xx", "ja")
	count := func(table string) int {
		t.Helper()
		var n int
		if err := f.fe.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if err := f.fe.TellOwnerUncheckedCLI(ctx, key, "agent-x", "2.1.999"); err == nil || !strings.Contains(err.Error(), "unsupported instance language") {
		t.Fatalf("an invalid instance language: %v, want the language error", err)
	}
	if n, k := count("chat_outbox"), count("chat_notices"); n != 0 || k != 0 {
		t.Fatalf("a render error queued %d posts and used %d keys", n, k)
	}
	// Secondary: with nothing queued, nothing can be posted later either.
	if posts, _ := f.dmPosts(); len(posts) != 0 {
		t.Fatalf("a render error posted %+v", posts)
	}

	f.fe.Language = "en"
	if err := f.fe.TellOwnerUncheckedCLI(ctx, key, "agent-x", "2.1.999"); err != nil {
		t.Fatal(err)
	}
	if n := count("chat_outbox"); n != 1 {
		t.Fatalf("after recovery %d posts queued, want 1", n)
	}
	const want = "設定された agent-x の CLI はバージョン 2.1.999 で、この hataori のビルドでは確認していないバージョンです。確認が済むまで、新しいスレッドが開始時に失敗することがあります。"
	waitFor(t, "the notice", func() bool {
		posts, _ := f.dmPosts()
		return len(posts) >= 1
	})
	if posts, _ := f.dmPosts(); len(posts) != 1 || posts[0].Message.Text != want {
		t.Fatalf("owner got %+v, want one %q", posts, want)
	}

	if err := f.fe.TellOwnerUncheckedCLI(ctx, key, "agent-x", "2.1.999"); err != nil {
		t.Fatal(err)
	}
	if n := count("chat_outbox"); n != 1 {
		t.Fatalf("the same key again: %d posts queued, want 1", n)
	}
}
