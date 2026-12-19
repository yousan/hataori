package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// An owner switch names the new agent in the scope's language, once. Other
// replacement reasons retain their line, in the language of the scope (#3006),
// even when they include an agent.
func TestAnAgentSwitchPostsOneLine(t *testing.T) {
	for _, tc := range []struct{ language, want, replaced string }{
		{"en", "This thread switched to other-agent.", ReplacedLine},
		{"ja", "このスレッドは other-agent に切り替わりました。",
			"エージェントにこのスレッドの会話が残っていないため、同じディレクトリで新しい会話を開始します。以前のやり取りはこのチャットスレッドにあることをエージェントに伝えます。"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			f := newFront(t, workspaces{})
			// The scope wins over the instance's language.
			f.fe.Language = "ja"
			if tc.language == "ja" {
				f.fe.Language = "en"
			}
			sc := f.fe.Scopes[channel]
			sc.Language = tc.language
			f.fe.Scopes[channel] = sc
			id, _ := f.started(t)
			stop := f.showing(t)
			f.event(t, id, "session_replaced", map[string]any{
				"new_session": 2, "reason": "agent switched", "agent": "other-agent",
			})
			for _, reason := range []string{"cannot resume", "unknown reason"} {
				f.event(t, id, "session_replaced", map[string]any{
					"new_session": 3, "reason": reason, "agent": "other-agent",
				})
			}
			// These choices before a turn have no replacement line.
			for _, reason := range []string{"trusted", "without project settings"} {
				f.event(t, id, "session_replaced", map[string]any{
					"new_session": 4, "reason": reason, "agent": "other-agent",
				})
			}
			f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
			want := "the prompt|" + tc.want + "|" + tc.replaced + "|" + tc.replaced + "|marker"
			if got := texts(f.postedUntil(t, id, "marker")); got != want {
				t.Fatalf("thread shows %q, want %q", got, want)
			}
			stop()

			// Replaying the events does not post the switch line again.
			if _, err := f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_cursors`); err != nil {
				t.Fatal(err)
			}
			f.showing(t)
			f.event(t, id, "text", map[string]any{"text": "after replay", "final": false})
			if got := texts(f.postedUntil(t, id, "after replay")); got != want+"|after replay" {
				t.Fatalf("thread after replay shows %q, want %q", got, want+"|after replay")
			}
		})
	}
}

// The two pending-switch outcomes use the merged catalog and the ordinary
// event/outbox cursor, so replay after a daemon restart posts neither twice.
func TestPendingAgentSwitchPostsEachNoticeOnce(t *testing.T) {
	for _, tc := range []struct{ language string }{{"en"}, {"ja"}} {
		t.Run(tc.language, func(t *testing.T) {
			f := newFront(t, workspaces{})
			sc := f.fe.Scopes[channel]
			sc.Language = tc.language
			f.fe.Scopes[channel] = sc
			id, _ := f.started(t)
			stop := f.showing(t)
			notice := func(state, reason string) {
				t.Helper()
				data, _ := json.Marshal(map[string]string{"agent": "other-agent", "state": state, "reason": reason})
				if err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
					_, err := tx.Append(context.Background(), control.Event{Thread: id, Kind: "agent_switch", Data: data})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			notice("pending", "")
			notice("not_applied", "agent_not_configured")
			f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
			pending, _ := agentSwitchText(tc.language, agentSwitchPending, "other-agent", "")
			refused, _ := agentSwitchText(tc.language, agentSwitchNotApplied, "other-agent", "agent_not_configured")
			want := "the prompt|" + pending + "|" + refused + "|marker"
			if got := texts(f.postedUntil(t, id, "marker")); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
			stop()
			if _, err := f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_cursors`); err != nil {
				t.Fatal(err)
			}
			f.showing(t)
			f.event(t, id, "text", map[string]any{"text": "after replay", "final": false})
			if got := texts(f.postedUntil(t, id, "after replay")); got != want+"|after replay" {
				t.Fatalf("replay: %q", got)
			}
		})
	}
}
