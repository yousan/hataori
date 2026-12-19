package discord

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// Use the real captured public thread response, including its parent and
// type. A channel response or a wrong parent cannot establish public access.
func TestThreadPrivacyUsesCapturedChannel(t *testing.T) {
	for _, file := range []string{"bot/rest-thread-from-message.json", "third/rest-get-channel.json"} {
		t.Run(file, func(t *testing.T) {
			r := newFakeREST(t)
			p := payload(t, file)
			r.serveJSON(t, "GET /channels/"+id(p["id"]), 200, p)
			d := testDriver(t, botID(t), r, nil)
			conv := surface.Conversation{Thread: id(p["id"])}
			if parent, ok := p["parent_id"].(string); ok {
				conv.Channel = parent
			}
			if file == "third/rest-get-channel.json" {
				conv.Channel = "not-the-parent"
			}
			private, err := d.PrivateThread(context.Background(), conv)
			if (err != nil) != (file == "third/rest-get-channel.json") || private != (file == "third/rest-get-channel.json") {
				t.Fatalf("private: %v, %v", private, err)
			}
			conv.Channel = "a different parent"
			if private, err := d.PrivateThread(context.Background(), conv); err == nil || !private {
				t.Fatalf("mismatch: %v, %v", private, err)
			}
		})
	}
}

// These real automated posts carry their own account IDs and content.
// In particular the webhook capture has an empty mentions array: literal
// addressing is used only for a refusal log, never to set Call.
func TestRejectedAutomatedCallsFromCaptures(t *testing.T) {
	for _, file := range []string{"calls/rest-post-by-bot.json", "calls/rest-webhook.json"} {
		t.Run(file, func(t *testing.T) {
			p := payload(t, file)
			// The recipient is the first literal user mention in the capture.
			mentions := userMentions(p["content"].(string))
			if len(mentions) == 0 {
				t.Fatal("capture has no literal user mention")
			}
			d := testDriver(t, mentions[0].id, newFakeREST(t), nil)
			var m wireMessage
			if err := json.Unmarshal(raw(t, p), &m); err != nil {
				t.Fatal(err)
			}
			var in surface.Inbound
			d.call(m, &in)
			if in.Call || !in.RejectedCall {
				t.Fatalf("call=%v rejected=%v", in.Call, in.RejectedCall)
			}
		})
	}
}

// Corrupt only validation metadata of a real captured public response. This
// tests refusal of invalid data, not an invented capture of a private thread.
func TestPrivateOptInDoesNotAcceptInvalidCapturedThreadMetadata(t *testing.T) {
	for _, bad := range []string{"parent", "type", "id"} {
		t.Run(bad, func(t *testing.T) {
			p := payload(t, "bot/rest-thread-from-message.json")
			requested := id(p["id"])
			conv := surface.Conversation{Channel: id(p["parent_id"]), Thread: requested}
			switch bad {
			case "parent":
				conv.Channel = "different-parent"
			case "type":
				p["type"] = 999
			case "id":
				p["id"] = conv.Channel
			}
			r := newFakeREST(t)
			r.serveJSON(t, "GET /channels/"+requested, 200, p)
			d := testDriver(t, botID(t), r, nil)
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			f := &chat.FrontEnd{Name: "discord", Driver: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Outbox: &chat.Outbox{Store: st}, AnswerPolicies: map[string]chat.AnswerPolicy{conv.Channel: {PrivateThreads: true}}}
			if err := f.CheckScopedLink(t.Context(), control.LinkRef{Client: "discord", Channel: conv.Channel, Thread: conv.Thread}, control.KindConversation, conv.Channel); err == nil {
				// Unknown privacy is refused: main keeps it retryable
				// rather than a confirmed-private ErrForbidden.
				t.Fatalf("invalid %s accepted under opt-in", bad)
			}
		})
	}
}
