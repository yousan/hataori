package chat

import (
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// jasc is the scope set to ja in the tests below.
const jasc = "jasc"

// jaScope sets the scope jasc's chat language to ja on a front end.
func jaScope(fe *FrontEnd) { fe.Scopes[jasc] = Scope{Enabled: true, Language: "ja"} }

// callerPingEnd runs a caller's turn of ada's message msg in scope and
// returns its one ping row: the line the sender is pinged with when the
// turn ends.
func callerPingEnd(t *testing.T, l *lampEvents, scope, outcome string, msg surface.MessageRef) Row {
	t.Helper()
	l.scope = scope
	l.sender("m1", sender{lamp: "message", msg: msg, ping: "ada"})
	l.send("turn_started", map[string]any{"by": "caller", "key": "m1", "from": "chat:ada"})
	rows := l.send("turn_ended", map[string]any{"by": "caller", "outcome": outcome, "background": 0})
	var pings []Row
	for _, r := range rows {
		if len(r.Message.Notify) > 0 {
			pings = append(pings, r)
		}
	}
	if len(pings) != 1 {
		t.Fatalf("outcome %q: %d pings in %+v", outcome, len(pings), rows)
	}
	return pings[0]
}

// checkPingParts checks what a ping row holds apart from its text: it
// notifies the sender once, decorates the sender's message when that is in
// the thread, else replies to nothing, and is the ping's part. They are the
// same in every language.
func checkPingParts(t *testing.T, r Row, reply surface.MessageRef, replies bool) {
	t.Helper()
	if r.Part != pingPart {
		t.Errorf("the ping is part %d, want %d", r.Part, pingPart)
	}
	if !r.Decoration {
		t.Errorf("the ping %+v is not a decoration", r)
	}
	if len(r.Message.Notify) != 1 || r.Message.Notify[0] != "ada" {
		t.Errorf("the ping notifies %v, want [ada]", r.Message.Notify)
	}
	if replies {
		if r.Message.ReplyTo == nil || *r.Message.ReplyTo != reply {
			t.Errorf("the ping replies to %+v, want the sender's message %+v", r.Message.ReplyTo, reply)
		}
		if r.ReplyToRow != nil {
			t.Errorf("the ping's row %+v, want no reply row", r.ReplyToRow)
		}
		if r.Conv != lampThread {
			t.Errorf("the ping is posted in %+v, want %+v", r.Conv, lampThread)
		}
	} else {
		if r.Message.ReplyTo != nil {
			t.Errorf("the ping replies to %+v, want nothing", r.Message.ReplyTo)
		}
		if r.ReplyToRow != nil {
			t.Errorf("the ping's row %+v, want no reply row", r.ReplyToRow)
		}
	}
}

// A ping line is rendered from the thread catalog (thread.ping.done,
// thread.ping.failed and thread.ping.waiting) in the language of the
// event's scope: Japanese in a scope set to ja, English in one with no
// language set, as before the line came from the catalog. What the ping
// holds apart from its text is the same in both languages.
func TestPingLinesFollowTheScopeLanguage(t *testing.T) {
	for _, c := range []struct{ outcome, en, ja string }{
		{"completion", "Done.", "完了しました。"},
		{"failure", "The turn failed.", "ターンが失敗しました。"},
		{"blocked", "Waiting for your answer.", "回答を待っています。"},
	} {
		t.Run(c.outcome, func(t *testing.T) {
			msg := surface.MessageRef{Conv: lampThread, ID: "m1"}
			plain := callerPingEnd(t, newLampEvents(t), "", c.outcome, msg)
			ja := callerPingEnd(t, newLampEvents(t, jaScope), jasc, c.outcome, msg)
			if plain.Message.Text != c.en {
				t.Errorf("no language set: pinged with %q, want %q", plain.Message.Text, c.en)
			}
			if ja.Message.Text != c.ja {
				t.Errorf("scope set to ja: pinged with %q, want %q", ja.Message.Text, c.ja)
			}
			checkPingParts(t, plain, msg, true)
			checkPingParts(t, ja, msg, true)
		})
	}
}

// A confined thread, such as a conversation a call opened, is never started
// with a prompt row: there the ping replies to nothing, in the language of
// its event's scope as in an ordinary thread.
func TestConfinedThreadPingFollowsTheScopeLanguage(t *testing.T) {
	for _, c := range []struct{ language, scope, want string }{
		{"", "", "The turn failed."},
		{"ja", jasc, "ターンが失敗しました。"},
	} {
		t.Run(c.language, func(t *testing.T) {
			l := newLampEvents(t)
			if c.language != "" {
				jaScope(l.f.fe)
			}
			// svThread reads the thread's kind from the threads table: a
			// conversation is confined, so the row is there before the turn
			// ends.
			_, err := l.f.fe.Outbox.Store.DB.Exec(`INSERT INTO threads (id, scope, key, title, repo, started_by, state, created_at, updated_at, workspace, kind, confined)
				VALUES (1, 'c1', 'k1', '', '', 'owner', 'creating', 0, 0, '', 'conversation', 1)`)
			if err != nil {
				t.Fatal(err)
			}
			// A call's message arrives in the channel, without a thread: the
			// sender's message ref is one the ping cannot reply to.
			msg := surface.MessageRef{Conv: surface.Conversation{Channel: channel}, ID: "m1"}
			for _, outcome := range []string{"failure", "blocked"} {
				var want string
				switch outcome {
				case "failure":
					want = c.want
				case "blocked":
					if c.language == "ja" {
						want = "回答を待っています。"
					} else {
						want = "Waiting for your answer."
					}
				}
				r := callerPingEnd(t, l, c.scope, outcome, msg)
				if r.Message.Text != want {
					t.Errorf("outcome %q: pinged with %q, want %q", outcome, r.Message.Text, want)
				}
				checkPingParts(t, r, surface.MessageRef{}, false)
			}
		})
	}
}
