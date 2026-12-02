package discord

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/yousan/hataori/internal/surface"
)

func historyCapture(t *testing.T, name string) map[string]any {
	t.Helper()
	return capture(t, "history/rest-history-"+name+".json")
}

func historyBody(t *testing.T, name string) map[string]any {
	t.Helper()
	return historyCapture(t, name)["body"].(map[string]any)
}

func historyRequest(t *testing.T, name string) (string, url.Values) {
	t.Helper()
	req := historyCapture(t, name)["request"].(map[string]any)
	u, err := url.Parse(req["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return req["method"].(string) + " " + u.Path, u.Query()
}

func historyServe(t *testing.T, r *fakeREST, names ...string) {
	t.Helper()
	for _, name := range names {
		key, _ := historyRequest(t, name)
		r.serve(t, key, "history/rest-history-"+name+".json")
	}
}

// Compare every actual request with the observation, including exclusive
// cursors. Query ordering may differ between Python and Go; values may not.
// This also rejects unexpected requests, including attachment downloads.
func historyRequests(t *testing.T, r *fakeREST, names ...string) {
	t.Helper()
	r.mu.Lock()
	got := slices.Clone(r.bodies)
	r.mu.Unlock()
	if len(got) != len(names) {
		t.Fatalf("requests=%d, want %d: %+v", len(got), len(names), got)
	}
	for i, name := range names {
		key, query := historyRequest(t, name)
		q, err := url.ParseQuery(got[i].query)
		if err != nil || got[i].key != key || !reflect.DeepEqual(q, query) || len(got[i].body) != 0 {
			t.Fatalf("request %d differs from %s: %+v, want %s %v", i, name, got[i], key, query)
		}
	}
}

type historyTransport func(*http.Request) (*http.Response, error)

func (f historyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func historyFixture(t *testing.T) (*Driver, *fakeREST, surface.Conversation) {
	t.Helper()
	r := newFakeREST(t)
	bot := snowflake.MustParse(id(historyBody(t, "bot")["id"]))
	d := testDriver(t, bot, r, nil)
	base := d.identity.base
	u, err := url.Parse(r.URL)
	if err != nil {
		t.Fatal(err)
	}
	d.identity.base = historyTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != u.Host {
			t.Errorf("history attempted a non-fixture request to %s", req.URL.Host)
			return nil, errors.New("non-fixture history request")
		}
		return base.RoundTrip(req)
	})
	// Exercise the real identity lookup through the existing transport too.
	d.identity.passed.Store(false)
	historyServe(t, r, "bot")
	thread := historyBody(t, "thread")
	return d, r, surface.Conversation{Channel: id(thread["parent_id"]), Thread: id(thread["id"])}
}

func TestHistoryCapturedCollections(t *testing.T) {
	t.Run("active", func(t *testing.T) {
		d, r, conv := historyFixture(t)
		observation := historyCapture(t, "active")
		if trimmed, ok := observation["trimmed"].(string); !ok || trimmed == "" {
			t.Fatal("fixture must disclose the collection's labelled trim")
		}
		threads := observation["body"].(map[string]any)["threads"].([]any)
		var want []string
		private := id(historyBody(t, "private-thread")["id"])
		sawPrivate := false
		for _, item := range threads {
			th := item.(map[string]any)
			if id(th["parent_id"]) != conv.Channel {
				t.Fatal("trimmed observation contains another channel")
			}
			if id(th["id"]) == private {
				sawPrivate = true
				continue
			}
			want = append(want, id(th["id"]))
		}
		if !sawPrivate || len(want) != 2 {
			t.Fatal("fixture needs two public threads and the real visible private thread")
		}
		slices.Sort(want)
		slices.Reverse(want)
		historyServe(t, r, "channel", "active")
		var got []string
		cursor := ""
		for i := 0; i < 2; i++ {
			page, err := d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Limit: 1, Before: cursor})
			if err != nil || len(page.Threads) != 1 {
				t.Fatalf("active: %+v %v", page, err)
			}
			th := page.Threads[0]
			if th.Conv.Channel != conv.Channel || th.Type != surface.PublicThread || th.Archived || th.Name == "" || th.Conv.Thread == private {
				t.Fatalf("public listing: %+v", th)
			}
			got = append(got, th.Conv.Thread)
			if i == 0 && page.Next != th.Conv.Thread || i == 1 && page.Next != "" {
				t.Fatalf("active continuation: %+v", page)
			}
			cursor = page.Next
		}
		if !slices.Equal(got, want) {
			t.Fatalf("active=%v want %v", got, want)
		}
		historyRequests(t, r, "bot", "channel", "active", "channel", "active")
	})
	t.Run("archived", func(t *testing.T) {
		d, r, conv := historyFixture(t)
		historyServe(t, r, "channel", "archived-1", "archived-2")
		cursor := ""
		var got, want []string
		for i := 1; i <= 2; i++ {
			name := fmt.Sprintf("archived-%d", i)
			_, q := historyRequest(t, name)
			if cursor != q.Get("before") {
				t.Fatalf("archive cursor=%q observed=%q", cursor, q.Get("before"))
			}
			page, err := d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Archived: true, Limit: 2, Before: cursor})
			if err != nil {
				t.Fatal(err)
			}
			for _, th := range page.Threads {
				if th.Conv.Channel != conv.Channel || th.Type != surface.PublicThread || !th.Archived || th.Name == "" {
					t.Fatalf("archive metadata: %+v", th)
				}
				got = append(got, th.Conv.Thread)
			}
			for _, th := range historyBody(t, name)["threads"].([]any) {
				want = append(want, id(th.(map[string]any)["id"]))
			}
			cursor = page.Next
		}
		if len(got) != 3 || !slices.Equal(got, want) || cursor != "" {
			t.Fatalf("archives=%v want=%v next=%q", got, want, cursor)
		}
		historyRequests(t, r, "bot", "channel", "archived-1", "channel", "archived-2")
	})
}

func TestHistoryCapturedBeforeTraversal(t *testing.T) {
	d, r, conv := historyFixture(t)
	historyServe(t, r, "thread", "last", "before-1", "before-2", "before-3", "before-4", "access-probe")
	names := []string{"last", "before-1", "before-2", "before-3", "before-4"}
	cursor := ""
	var got, want []string
	own, forwards := 0, 0
	for i, name := range names {
		_, query := historyRequest(t, name)
		if i == 4 {
			// A short notice-only page already ended ordinary traversal. Explicitly
			// request the observed empty terminal page to test the permission probe.
			if cursor != "" {
				t.Fatal("short page did not terminate traversal")
			}
			cursor = query.Get("before")
		}
		if cursor != query.Get("before") {
			t.Fatalf("%s: cursor %q differs from observation %q", name, cursor, query.Get("before"))
		}
		page, err := d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2, Before: cursor})
		if err != nil || page.Type != surface.PublicThread {
			t.Fatalf("%s: %+v %v", name, page, err)
		}
		rawMessages := historyCapture(t, name)["body"].([]any)
		expected := map[string]map[string]any{}
		for _, item := range rawMessages {
			m := item.(map[string]any)
			if int(m["type"].(float64)) == 21 {
				continue
			}
			expected[id(m["id"])] = m
			want = append(want, id(m["id"]))
		}
		var pageIDs []string
		for _, m := range page.Messages {
			raw := expected[m.Ref.ID]
			if raw == nil {
				t.Fatalf("unexpected/notice message: %+v", m)
			}
			tm, err := time.Parse(time.RFC3339Nano, raw["timestamp"].(string))
			author := id(raw["author"].(map[string]any)["id"])
			if err != nil || m.Ref.Conv != conv || m.Type != surface.PublicThread || m.Text != raw["content"] || m.Author.Kind != surface.Bot || m.Author.ID != author || !m.Time.Equal(tm) || m.Own != (author == d.botID.String()) {
				t.Fatalf("lost captured metadata: %+v", m)
			}
			if m.Own {
				own++
			}
			if len(m.Forwarded) > 0 {
				forwards++
			}
			pageIDs = append(pageIDs, m.Ref.ID)
			got = append(got, m.Ref.ID)
		}
		if !slices.IsSorted(pageIDs) || len(page.Messages) != len(expected) {
			t.Fatalf("%s: chronological messages %v expected %v", name, pageIDs, expected)
		}
		if len(rawMessages) == 2 {
			ids := []string{id(rawMessages[0].(map[string]any)["id"]), id(rawMessages[1].(map[string]any)["id"])}
			slices.Sort(ids)
			if page.Before != ids[0] || page.After != ids[1] {
				t.Fatalf("raw cursors: %+v want %v", page, ids)
			}
		} else if page.Before != "" || page.After != "" {
			t.Fatalf("short/empty page continued: %+v", page)
		}
		cursor = page.Before
	}
	slices.Sort(got)
	slices.Sort(want)
	if len(got) != 6 || len(slices.Compact(slices.Clone(got))) != 6 || !slices.Equal(got, want) || own != 1 || forwards != 1 {
		t.Fatalf("delivered=%v want=%v own=%d forwards=%d", got, want, own, forwards)
	}
	historyRequests(t, r, "bot", "thread", "last", "thread", "before-1", "thread", "before-2", "thread", "before-3", "thread", "before-4", "access-probe")
}

func TestHistoryCapturedIndividualAndForward(t *testing.T) {
	d, r, conv := historyFixture(t)
	historyServe(t, r, "thread", "after", "single", "forward-attachment", "channel", "opening")
	_, q := historyRequest(t, "after")
	page, err := d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2, After: q.Get("after")})
	if err != nil || len(page.Messages) != 1 || page.Before != "" || page.After != "" {
		t.Fatalf("after: %+v %v", page, err)
	}
	single := historyBody(t, "single")
	msg, err := d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: id(single["id"])})
	if err != nil || msg.Ref != page.Messages[0].Ref || msg.Text != single["content"] || msg.Own {
		t.Fatalf("individual: %+v %v", msg, err)
	}
	forward := historyBody(t, "forward-attachment")
	msg, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: id(forward["id"])})
	if err != nil || msg.Text != "" || len(msg.Files) != 0 || len(msg.Forwarded) != 1 || msg.Own {
		t.Fatalf("forward: %+v %v", msg, err)
	}
	snapshot := forward["message_snapshots"].([]any)[0].(map[string]any)["message"].(map[string]any)
	file := snapshot["attachments"].([]any)[0].(map[string]any)
	if msg.Forwarded[0].Text != snapshot["content"] || len(msg.Forwarded[0].Files) != 1 {
		t.Fatalf("forwarded text/files: %+v", msg)
	}
	f := msg.Forwarded[0].Files[0]
	if f.ID != id(file["id"]) || f.Name != file["filename"] || f.Size != int64(file["size"].(float64)) || f.ContentType != file["content_type"] || f.URL != file["url"] {
		t.Fatalf("forwarded file metadata: %+v", f)
	}
	opening, err := d.ReadMessage(context.Background(), surface.MessageRef{Conv: surface.Conversation{Channel: conv.Channel}, ID: conv.Thread})
	if err != nil || opening.Ref.Conv.Thread != "" || opening.Ref.ID != conv.Thread || opening.Text != historyBody(t, "opening")["content"] {
		t.Fatalf("opening: %+v %v", opening, err)
	}
	historyRequests(t, r, "bot", "thread", "after", "thread", "single", "thread", "forward-attachment", "channel", "opening")
}

func TestHistoryCapturedPrivateRefusal(t *testing.T) {
	for _, bare := range []bool{false, true} {
		for _, single := range []bool{false, true} {
			t.Run(fmt.Sprintf("bare=%v/single=%v", bare, single), func(t *testing.T) {
				d, r, conv := historyFixture(t)
				private := historyBody(t, "private-thread")
				if private["member"] == nil || id(private["member"].(map[string]any)["user_id"]) != d.botID.String() || int(private["type"].(float64)) != 12 {
					t.Fatal("observation must be a private thread visible to this bot")
				}
				conv.Thread = id(private["id"])
				if bare {
					conv = surface.Conversation{Channel: conv.Thread}
				}
				historyServe(t, r, "private-thread")
				var err error
				if single {
					_, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: id(private["last_message_id"])})
				} else {
					_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2})
				}
				if !errors.Is(err, surface.ErrRefused) {
					t.Fatalf("private read not refused: %v", err)
				}
				historyRequests(t, r, "bot", "private-thread")
			})
		}
	}
}

func TestHistoryCapturedGETErrors(t *testing.T) {
	for _, name := range []string{"unknown-message", "refused-thread", "refused-messages"} {
		t.Run(name, func(t *testing.T) {
			d, r, conv := historyFixture(t)
			key, q := historyRequest(t, name)
			var err error
			switch name {
			case "unknown-message":
				historyServe(t, r, "thread", name)
				_, err = d.ReadMessage(context.Background(), surface.MessageRef{Conv: conv, ID: path.Base(key)})
			case "refused-thread":
				historyServe(t, r, name)
				conv.Thread = path.Base(key)
				_, err = d.ReadMessages(context.Background(), conv, surface.MessageQuery{Limit: 2})
			case "refused-messages":
				// The driver's channel lookup would already refuse this nonmember
				// private thread. Replay its independently observed message-endpoint
				// refusal at the REST/error boundary, without inventing a successful
				// channel lookup or claiming this route is reachable through the driver.
				historyServe(t, r, name)
				channel := path.Base(strings.TrimSuffix(strings.TrimPrefix(key, "GET "), "/messages"))
				err = historyError("read chat messages", d.client.Do(rest.GetMessages.Compile(discord.QueryValues{"limit": q.Get("limit")}, snowflake.MustParse(channel)), nil, nil))
			}
			observed := historyCapture(t, name)
			var service *Error
			if !errors.As(err, &service) || service.Status != int(observed["status"].(float64)) || service.Code != int(observed["body"].(map[string]any)["code"].(float64)) || !errors.Is(err, surface.ErrRefused) || errors.Is(err, ErrCursor) {
				t.Fatalf("lost captured GET refusal: %v", err)
			}
			if name == "unknown-message" {
				historyRequests(t, r, "bot", "thread", name)
			} else {
				historyRequests(t, r, "bot", name)
			}
		})
	}
}

// The real active observation is intentionally trimmed to the fixture channel.
// This composed parent variation supplements it; it is not another capture.
func TestHistorySupplementalForeignParent(t *testing.T) {
	d, r, conv := historyFixture(t)
	collection := historyBody(t, "active")
	for _, item := range collection["threads"].([]any) {
		th := item.(map[string]any)
		if id(th["id"]) == conv.Thread {
			th["parent_id"] = "1000000000000000999"
		}
	}
	historyServe(t, r, "channel")
	key, _ := historyRequest(t, "active")
	r.serveJSON(t, key, 200, collection)
	page, err := d.ListThreads(context.Background(), conv.Channel, surface.ThreadQuery{Limit: 100})
	if err != nil || len(page.Threads) != 1 || page.Threads[0].Conv.Thread == conv.Thread || page.Threads[0].Type != surface.PublicThread {
		t.Fatalf("foreign parent or private thread escaped filtering: %+v %v", page, err)
	}
	historyRequests(t, r, "bot", "channel", "active")
}
