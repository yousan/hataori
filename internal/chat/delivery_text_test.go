package chat

import (
	"context"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// Parameters with bytes a template or a careless replacement would change:
// they must reach the line exactly as the event stored them (#3001).
const (
	deliveryReason  = "the window took no input {{.reason}} <b>&amp;</b> 。"
	deliveryText    = "held input\n  second line {{.text}} 100%"
	deliveryMachine = "mac-1 {{.machine}} ü"
)

// With no language set anywhere, the input-waiting, undelivered-input and
// machine-placed lines are the words they were before the catalog (#3001),
// byte for byte: the catalog's English, not a fallback.
func TestDeliveryLinesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, scope := range []string{channel, "unknown"} {
		for _, c := range []struct {
			id     string
			values map[string]string
			want   string
		}{
			{"delivery.input_waiting", map[string]string{"reason": deliveryReason},
				"The message is waiting: " + deliveryReason + "."},
			{"delivery.input_failed", map[string]string{"reason": deliveryReason},
				"The input was not delivered: " + deliveryReason + "."},
			{"delivery.input_failed_text", map[string]string{"reason": deliveryReason, "text": deliveryText},
				"The input was not delivered: " + deliveryReason + ".\n" + deliveryText},
			{"delivery.placed", map[string]string{"machine": deliveryMachine},
				"Placed on machine " + deliveryMachine + "."},
		} {
			if got := f.scopeText(scope, c.id, "not rendered", c.values); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
	}
}

// The input-waiting, undelivered-input (with and without the input's text)
// and machine-placed lines are in the language of the thread's scope:
// Japanese in a scope whose language is ja, English from the same events
// in a scope with none. The reason, the input's text and the machine name
// pass through byte for byte, and an undelivered input still replies to
// the message it came from (#3001).
func TestDeliveryLinesFollowTheThreadsScope(t *testing.T) {
	f := activityFront(t)
	for _, c := range []struct {
		channel, waiting, failed, failedText, placed string
	}{
		{channel,
			"メッセージは待機中です: " + deliveryReason + "。",
			"入力を配信できませんでした: " + deliveryReason + "。",
			"入力を配信できませんでした: " + deliveryReason + "。\n" + deliveryText,
			"マシン " + deliveryMachine + " に配置しました。"},
		{"c2",
			"The message is waiting: " + deliveryReason + ".",
			"The input was not delivered: " + deliveryReason + ".",
			"The input was not delivered: " + deliveryReason + ".\n" + deliveryText,
			"Placed on machine " + deliveryMachine + "."},
	} {
		id := f.startedIn(t, surface.Conversation{Channel: c.channel})
		conv := f.conv(id)
		link := control.LinkRef{Client: f.fe.Name, Channel: conv.Channel, Thread: conv.Thread}

		f.event(t, id, "input_waiting", map[string]any{"input": "40", "reason": deliveryReason})
		f.postedUntil(t, id, c.waiting)

		f.event(t, id, "input_failed", map[string]any{"input": "41", "key": "plain-message", "reason": deliveryReason, "link": link})
		calls := f.postedUntil(t, id, c.failed)
		if r := calls[len(calls)-1].Message.ReplyTo; r == nil || r.Conv != conv || r.ID != "plain-message" {
			t.Errorf("%s: failure without text replies to %+v", c.channel, r)
		}

		f.event(t, id, "input_failed", map[string]any{"input": "42", "key": "held-message", "reason": deliveryReason, "text": deliveryText, "link": link})
		calls = f.postedUntil(t, id, c.failedText)
		if r := calls[len(calls)-1].Message.ReplyTo; r == nil || r.Conv != conv || r.ID != "held-message" {
			t.Errorf("%s: failure with text replies to %+v", c.channel, r)
		}

		// A placement event belongs to the thread, not to a session.
		err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
			_, err := tx.Append(context.Background(), control.Event{Thread: id, Kind: "placement",
				Data: []byte(`{"machine":` + strconv.Quote(deliveryMachine) + `,"pending":false,"reason":""}`)})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		f.postedUntil(t, id, c.placed)
	}
}
