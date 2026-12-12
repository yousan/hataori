package chat

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A thread that moved to its scope's fallback agent (core.WorkerFallbackMove)
// posts the one line of the move, in the scope's language, for the
// session_replaced event of the move, and nothing more for it; an agent
// switch that is not the move keeps the line of a replaced conversation.
func TestAWorkerFallbackMovePostsOneLine(t *testing.T) {
	f := newFront(t, workspaces{})
	sc := f.fe.Scopes[channel]
	sc.Language = "ja"
	f.fe.Scopes[channel] = sc
	id, _ := f.started(t)
	f.showing(t)
	ctx := context.Background()
	replaced := func(old, new int64, agent string, move bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"session": old, "new_session": new, "reason": "agent switched", "agent": agent})
		if err := f.fe.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
			if move {
				// What core.SwitchAgent records for the move's key.
				key := "switch:" + channel + "\x00worker fallback " + strconv.FormatInt(int64(id), 10)
				if _, err := tx.Accept(ctx, key, []byte(strconv.FormatInt(new, 10))); err != nil {
					return err
				}
			}
			_, err := tx.Append(ctx, control.Event{Thread: id, Kind: "session_replaced", Data: b})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	posts := func() string {
		var ps []fake.Call
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpPost {
				ps = append(ps, c)
			}
		}
		return texts(ps)
	}
	moved := "エージェントの利用枠を使い切ったため、このスレッドは spare に移りました。"

	replaced(1, 2, "other", false) // a switch someone asked for
	replaced(2, 3, "spare", true)  // the move
	replaced(3, 4, "spare", false) // a later switch, not the move
	want := "the prompt|" + ReplacedLine + "|" + moved + "|" + ReplacedLine
	var got string
	waitFor(t, want, func() bool {
		got = posts()
		return strings.Count(got, "|") >= strings.Count(want, "|")
	})
	if got != want {
		t.Fatalf("thread shows %q, want %q", got, want)
	}
	if n := strings.Count(got, moved); n != 1 {
		t.Fatalf("the move's line posted %d times", n)
	}
}
