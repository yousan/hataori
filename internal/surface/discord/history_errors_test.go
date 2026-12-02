package discord

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func TestHistoryErrorsDoNotDiscardCursors(t *testing.T) {
	channel := payload(t, "third/rest-get-channel.json")
	conv := surface.Conversation{Channel: id(channel["id"])}
	for _, endpoint := range []string{"channel", "active", "archived", "messages", "message"} {
		for _, fixture := range []string{"bot/rest-history-unknown-channel.json", "second/rest-delete-thread-refused.json", "bot/rest-history-bad-cursor.json"} {
			t.Run(endpoint+"/"+fixture, func(t *testing.T) {
				r := newFakeREST(t)
				d := testDriver(t, 1, r, nil)
				path := "GET /channels/" + conv.Channel
				if endpoint == "channel" {
					r.serve(t, path, fixture)
				} else {
					r.serve(t, path, "third/rest-get-channel.json")
				}
				switch endpoint {
				case "active":
					path = "GET /guilds/" + id(channel["guild_id"]) + "/threads/active"
				case "archived":
					path += "/threads/archived/public"
				case "messages":
					path += "/messages"
				case "message":
					path += "/messages/1000000000000000037"
				}
				if endpoint != "channel" {
					// Replay an existing captured error body on each read route.
					// This is error classification, not new endpoint evidence.
					r.serve(t, path, fixture)
				}
				var err error
				switch endpoint {
				case "active", "archived":
					_, err = d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Archived: endpoint == "archived", Limit: 2})
				case "message":
					_, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: "1000000000000000037"})
				default:
					_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2})
				}
				var service *Error
				captured := capture(t, fixture)
				if !errors.As(err, &service) || service.Status != int(captured["status"].(float64)) || service.Code != int(captured["body"].(map[string]any)["code"].(float64)) {
					t.Fatalf("lost service reason: %v", err)
				}
				if errors.Is(err, ErrCursor) {
					t.Fatalf("history refusal incorrectly tells consumer to discard cursor: %v", err)
				}
				if service.Code == codeUnknownChannel {
					if !errors.Is(err, surface.ErrGone) {
						t.Fatalf("unknown channel not classified as gone: %v", err)
					}
				} else if !errors.Is(err, surface.ErrRefused) {
					t.Fatalf("service refusal not classified: %v", err)
				}
			})
		}
	}
}

func TestHistoryDeletedCursorProbeFallsBackOnce(t *testing.T) {
	for _, direction := range []string{"before", "after"} {
		for _, outcome := range []string{"readable", "permission-refused", "cursor-permission-refused", "deleted", "same", "absent"} {
			t.Run(direction+"/"+outcome, func(t *testing.T) {
				thread := payload(t, "unbroken/rest-thread-for-pages.json")
				cursor := "1000000000000000043"
				last := "1000000000000000047"
				switch outcome {
				case "same":
					last = cursor
				case "absent":
					last = ""
				}
				if last != "" {
					thread["last_message_id"] = last
				}
				conv := surface.Conversation{Channel: id(thread["parent_id"]), Thread: id(thread["id"])}
				r := newFakeREST(t)
				d := testDriver(t, 1, r, nil)
				r.serveJSON(t, "GET /channels/"+conv.Thread, 200, thread)
				key := "GET /channels/" + conv.Thread + "/messages"
				r.serve(t, key, "unbroken/rest-history-page-4.json")
				// Unknown Message is an unmodified captured error body; its
				// original endpoint was DELETE, not a new GET observation.
				if outcome == "cursor-permission-refused" {
					r.serve(t, key+"/"+cursor, "second/rest-delete-thread-refused.json")
				} else {
					r.serve(t, key+"/"+cursor, "bot/rest-delete-again.json")
				}
				if last != "" && last != cursor {
					switch outcome {
					case "readable":
						// The unmodified captured message object supplies the
						// successful probe body, not an invented message shape.
						r.serveJSON(t, key+"/"+last, 200, body(t, "unbroken/rest-history-page-3.json")[0])
					case "permission-refused":
						r.serve(t, key+"/"+last, "second/rest-delete-thread-refused.json")
					case "deleted":
						r.serve(t, key+"/"+last, "bot/rest-delete-again.json")
					}
				}
				q := surface.MessageQuery{Limit: 2}
				if direction == "before" {
					q.Before = cursor
				} else {
					q.After = cursor
				}
				page, err := d.ReadMessages(context.Background(), conv, q)
				if outcome == "readable" {
					if err != nil || len(page.Messages) != 0 || page.Type != surface.PublicThread {
						t.Fatalf("deleted cursor did not recover through current last message: %+v %v", page, err)
					}
				} else if err == nil || !errors.Is(err, surface.ErrRefused) || errors.Is(err, ErrCursor) {
					t.Fatalf("unverified empty history was accepted or misclassified: %v", err)
				}
				wantProbes := 2
				if last == "" || last == cursor || outcome == "cursor-permission-refused" {
					wantProbes = 1
				}
				if r.called(key+"/") != wantProbes {
					t.Fatalf("probe count=%d want %d", r.called(key+"/"), wantProbes)
				}
			})
		}
	}
}
