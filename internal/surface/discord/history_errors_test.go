package discord

import (
	"context"
	"errors"
	"fmt"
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

func TestHistoryLocalInputRefusals(t *testing.T) {
	for _, name := range []string{"list-limit", "read-limit", "active-cursor", "archive-cursor", "message-cursor", "single-id", "both-cursors"} {
		t.Run(name, func(t *testing.T) {
			r := newFakeREST(t)
			d := testDriver(t, 1, r, nil)
			conv := surface.Conversation{Channel: "1000000000000000001"}
			var err error
			switch name {
			case "list-limit":
				_, err = d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{})
			case "read-limit":
				_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{})
			case "active-cursor":
				_, err = d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Limit: 2, Before: "invalid"})
			case "archive-cursor":
				_, err = d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Archived: true, Limit: 2, Before: "invalid"})
			case "message-cursor":
				_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2, Before: "invalid"})
			case "single-id":
				_, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: "invalid"})
			case "both-cursors":
				_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2, Before: "1000000000000000002", After: "1000000000000000003"})
			}
			if !errors.Is(err, surface.ErrRefused) || r.called("") != 0 {
				t.Fatalf("invalid input must refuse without a request: err=%v requests=%d", err, r.called(""))
			}
		})
	}
}

func TestHistoryParentBindingRefusesBeforeReading(t *testing.T) {
	for _, shape := range []string{"wrong-parent", "thread-as-channel", "channel-as-thread"} {
		for _, single := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/single=%v", shape, single), func(t *testing.T) {
				thread := payload(t, "unbroken/rest-thread-for-pages.json")
				conv := surface.Conversation{Channel: "1000000000000000999", Thread: id(thread["id"])}
				if shape == "thread-as-channel" {
					conv = surface.Conversation{Channel: conv.Thread}
				} else if shape == "channel-as-thread" {
					thread = payload(t, "third/rest-get-channel.json")
					conv.Thread = id(thread["id"])
				}
				r := newFakeREST(t)
				d := testDriver(t, 1, r, nil)
				r.serveJSON(t, "GET /channels/"+id(thread["id"]), 200, thread)
				var err error
				if single {
					_, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: "1000000000000000043"})
				} else {
					_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2})
				}
				if !errors.Is(err, surface.ErrRefused) || r.called("") != 1 {
					t.Fatalf("parent binding refusal must precede message GET: err=%v requests=%d", err, r.called(""))
				}
			})
		}
	}
}

func TestHistoryArchiveOverflowRefusesPartialPage(t *testing.T) {
	for _, more := range []bool{false, true} {
		t.Run(fmt.Sprintf("more=%v", more), func(t *testing.T) {
			channel := payload(t, "third/rest-get-channel.json")
			archived := payload(t, "second/rest-set-thread-archived.json")
			r := newFakeREST(t)
			d := testDriver(t, 1, r, nil)
			r.serveJSON(t, "GET /channels/"+id(channel["id"]), 200, channel)
			// Deliberately oversized composed envelope tests the defensive
			// boundary. It is not an observation of a real archive response.
			key := "GET /channels/" + id(channel["id"]) + "/threads/archived/public"
			r.serveJSON(t, key, 200, map[string]any{"threads": []any{archived, archived}, "has_more": more})
			page, err := d.ListThreads(context.Background(), id(channel["id"]), surface.ThreadQuery{Archived: true, Limit: 1})
			if err == nil || len(page.Threads) != 0 || page.Next != "" {
				t.Fatalf("archive overflow returned a lossy or invalid continuation: %+v err=%v", page, err)
			}
		})
	}
}

func TestHistoryListingDirectConversationIsRefused(t *testing.T) {
	channel := payload(t, "third/rest-get-direct-channel.json")
	r := newFakeREST(t)
	d := testDriver(t, 1, r, nil)
	r.serve(t, "GET /channels/"+id(channel["id"]), "third/rest-get-direct-channel.json")
	_, err := d.ListThreads(context.Background(), id(channel["id"]), surface.ThreadQuery{Limit: 2})
	if !errors.Is(err, surface.ErrRefused) || r.called("") != 1 {
		t.Fatalf("direct conversation must refuse before a collection GET: err=%v requests=%d", err, r.called(""))
	}
}

func TestHistoryMessageOverflowRefusesPartialPage(t *testing.T) {
	for _, direction := range []string{"last", "before", "after"} {
		t.Run(direction, func(t *testing.T) {
			d, r, conv := historyFixture(t)
			historyServe(t, r, "thread", "last")
			// The real two-message body is deliberately served for a one-row
			// request: a defensive composition, not a service observation.
			q := surface.MessageQuery{Limit: 1}
			if direction == "before" {
				q.Before = "1000000000000000026"
			} else if direction == "after" {
				q.After = "1000000000000000025"
			}
			page, err := d.ReadMessages(context.Background(), conv, q)
			if err == nil || len(page.Messages) != 0 || page.Before != "" || page.After != "" || page.Type != "" {
				t.Fatalf("message overflow returned a lossy partial page: %+v err=%v", page, err)
			}
		})
	}
}

func TestHistoryCanonicalConversation(t *testing.T) {
	t.Run("list-roundtrip", func(t *testing.T) {
		d, r, conv := historyFixture(t)
		historyServe(t, r, "channel", "active", "thread", "last")
		page, err := d.ListThreads(context.Background(), "000"+conv.Channel, surface.ThreadQuery{Limit: 100})
		if err != nil || len(page.Threads) != 2 {
			t.Fatalf("list: %+v %v", page, err)
		}
		for _, thread := range page.Threads {
			if thread.Conv.Channel != conv.Channel {
				t.Fatalf("noncanonical channel: %+v", thread.Conv)
			}
		}
		selected := page.Threads[len(page.Threads)-1].Conv
		if selected != conv {
			t.Fatalf("selected thread: %+v, want %+v", selected, conv)
		}
		messages, err := d.ReadMessages(context.Background(), selected, surface.MessageQuery{Limit: 2})
		if err != nil || len(messages.Messages) != 2 || messages.Messages[0].Ref.Conv != conv {
			t.Fatalf("list/read roundtrip: %+v %v", messages, err)
		}
	})
	for _, single := range []bool{false, true} {
		t.Run(fmt.Sprintf("read/single=%v", single), func(t *testing.T) {
			d, r, conv := historyFixture(t)
			historyServe(t, r, "thread", "last", "single")
			input := surface.Conversation{Channel: "000" + conv.Channel, Thread: "000" + conv.Thread}
			if single {
				m, err := d.ReadMessage(context.Background(), surface.MessageRef{Conv: input, ID: "000" + id(historyBody(t, "single")["id"])})
				if err != nil || m.Ref.Conv != conv || m.Ref.ID != id(historyBody(t, "single")["id"]) {
					t.Fatalf("noncanonical single identity: %+v %v", m, err)
				}
			} else {
				page, err := d.ReadMessages(context.Background(), input, surface.MessageQuery{Limit: 2})
				if err != nil || len(page.Messages) != 2 {
					t.Fatalf("read: %+v %v", page, err)
				}
				for _, m := range page.Messages {
					if m.Ref.Conv != conv {
						t.Fatalf("noncanonical message identity: %+v", m)
					}
				}
			}
		})
	}
}
