package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// inspected replays the captures in testdata/v10/init by their request's
// path. edit, when not nil, may change a response before it is sent.
func inspected(t *testing.T, edit func(path string, body any) any) *Inspector {
	t.Helper()
	type capture struct {
		Request struct{ Path string }
		Status  int
		Body    any
	}
	byPath := map[string]capture{}
	files, _ := filepath.Glob("testdata/v10/init/*.json")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c capture
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		key := c.Request.Path
		if c.Status == http.StatusUnauthorized {
			key = "unauthorized"
		}
		byPath[key] = c
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := byPath[r.URL.RequestURI()]
		if r.Header.Get("Authorization") != "Bot good-token" {
			c, ok = byPath["unauthorized"]
		}
		if r.Method != http.MethodGet || !ok {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusTeapot)
			return
		}
		if edit != nil {
			c.Body = edit(r.URL.Path, c.Body)
		}
		w.WriteHeader(c.Status)
		json.NewEncoder(w).Encode(c.Body)
	}))
	t.Cleanup(srv.Close)
	i, err := NewInspector(" good-token\n")
	if err != nil {
		t.Fatal(err)
	}
	i.URL = srv.URL
	return i
}

func TestInspectCaptures(t *testing.T) {
	ctx := context.Background()
	i := inspected(t, nil)
	bot, err := i.Bot(ctx)
	if err != nil || bot != (Person{ID: "1000000000000000010", Name: "name-1"}) {
		t.Fatalf("bot %+v, %v", bot, err)
	}
	app, err := i.Application(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Application{ID: "1000000000000000010", MessageContent: true,
		Owners: []Person{{ID: "1000000000000000001", Name: "name-2"}}}); !reflect.DeepEqual(app, want) {
		t.Errorf("application %+v, want %+v", app, want)
	}
	servers, err := i.Servers(ctx)
	if err != nil || len(servers) != 2 || servers[1].Name != "name-11" {
		t.Fatalf("servers %+v, %v", servers, err)
	}
	got, err := i.Channels(ctx, servers[1], bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Those outside a category first, then by category; three of them are
	// closed to everyone and open to the bot by a rule of its own.
	want := []Channel{
		{ID: "1000000000000000019", Name: "name-8", Text: true},
		{ID: "1000000000000000020", Name: "name-9", Text: true},
		{ID: "1000000000000000021", Name: "hataori-test-history", Text: true},
		{ID: "1000000000000000015", Name: "name-5", Category: "name-3", Text: true},
		{ID: "1000000000000000017", Name: "name-7", Category: "name-3", Text: true},
		{ID: "1000000000000000016", Name: "name-5", Category: "name-4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("channels:\n got %+v\nwant %+v", got, want)
	}
}

// The captured channel that only the bot's own rule opens, with that rule and
// others changed as Discord's documentation describes them.
func TestInspectMissingPermissions(t *testing.T) {
	const id = "1000000000000000020"
	rule := func(kind int, id, allow, deny string) any {
		return map[string]any{"id": id, "type": kind, "allow": allow, "deny": deny}
	}
	everyone := rule(0, "1000000000000000012", "0", "1024") // closes the channel
	const role, bot = "1000000000000000018", "1000000000000000010"
	for name, c := range map[string]struct {
		rules   []any
		base    string
		missing []string
		visible bool
	}{
		"closed":                {rules: []any{everyone}, missing: []string{"View Channel"}},
		"opened by its role":    {rules: []any{everyone, rule(0, role, "1024", "0")}, visible: true},
		"opened by another":     {rules: []any{everyone, rule(0, "1000000000000000011", "1024", "0")}, missing: []string{"View Channel"}},
		"the bot over its role": {rules: []any{rule(1, bot, "0", "34359738368"), rule(0, role, "34359738368", "0")}, missing: []string{"Create Public Threads"}, visible: true},
		"administrator":         {rules: []any{everyone}, base: "8", visible: true},
		"nothing at all": {base: "0", missing: []string{"View Channel", "Read Message History", "Create Public Threads",
			"Send Messages in Threads", "Attach Files", "Add Reactions"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			i := inspected(t, func(path string, body any) any {
				list, _ := body.([]any)
				for _, v := range list {
					m := v.(map[string]any)
					if m["id"] == id {
						m["permission_overwrites"] = c.rules
					}
					if c.base != "" && path == "/users/@me/guilds" {
						m["permissions"] = c.base
					}
				}
				return body
			})
			servers, err := i.Servers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			channels, err := i.Channels(ctx, servers[1], bot)
			if err != nil {
				t.Fatal(err)
			}
			for _, ch := range channels {
				if ch.ID == id && (!reflect.DeepEqual(ch.Missing, c.missing) || ch.Visible() != c.visible) {
					t.Errorf("missing %q, visible %v; want %q, %v", ch.Missing, ch.Visible(), c.missing, c.visible)
				}
			}
		})
	}
}

// No application of a team was at hand to capture: this is the captured one,
// with "team" as Discord documents it.
func TestInspectTeam(t *testing.T) {
	member := func(id, name string, state int) any {
		return map[string]any{"membership_state": state, "user": map[string]any{"id": id, "username": name}}
	}
	i := inspected(t, func(_ string, body any) any {
		m := body.(map[string]any)
		m["flags"] = 0
		m["team"] = map[string]any{"members": []any{member("1000000000000000002", "a", 2), member("1000000000000000003", "invited", 1), member("1000000000000000004", "b", 2)}}
		return m
	})
	app, err := i.Application(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []Person{{"1000000000000000002", "a"}, {"1000000000000000004", "b"}}; !reflect.DeepEqual(app.Owners, want) || app.MessageContent {
		t.Errorf("%+v, want the owners %+v and no Message Content", app, want)
	}
}

func TestInspectErrorsKeepTheTokenOut(t *testing.T) {
	ctx := context.Background()
	i := inspected(t, nil)
	i.token = "a-refused-token"
	if _, err := i.Bot(ctx); err != ErrToken {
		t.Errorf("a refused token: %v", err)
	}
	broken := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer broken.Close()
	i.URL = broken.URL
	if _, err := i.Bot(ctx); err == nil || strings.Contains(err.Error(), "token") {
		t.Errorf("no connection: %v", err)
	}
	for _, bad := range []string{"", " \n", "two words", "line\nline", "t\x00oken", strings.Repeat("x", 5000)} {
		if _, err := NewInspector(bad); err == nil || bad != "" && strings.Contains(err.Error(), strings.TrimSpace(bad)) && strings.TrimSpace(bad) != "" {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
}

func TestInspectWaitsOutARateLimit(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"id":"1","username":"b","bot":true}`))
	}))
	defer srv.Close()
	i, err := NewInspector("t")
	if err != nil {
		t.Fatal(err)
	}
	i.URL = srv.URL
	var waited time.Duration
	i.sleep = func(_ context.Context, d time.Duration) error { waited += d; return nil }
	if _, err := i.Bot(context.Background()); err != nil || waited < 2*time.Second {
		t.Errorf("waited %v, %v", waited, err)
	}
}

func TestInviteAsksForNothingElse(t *testing.T) {
	const want = "https://discord.com/oauth2/authorize?client_id=1&scope=bot+applications.commands&permissions=309237744704"
	if got := (Application{ID: "1"}).InviteURL(); got != want {
		t.Errorf("got %s", got)
	}
}
