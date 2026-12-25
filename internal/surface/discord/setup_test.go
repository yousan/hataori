package discord

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// saysHow checks that err ends the start, says every want, and shows no
// token.
func saysHow(t *testing.T, err error, want ...string) {
	t.Helper()
	if !errors.Is(err, surface.ErrMisconfigured) {
		t.Fatalf("%v: not surface.ErrMisconfigured", err)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%q does not say %q", err, w)
		}
	}
	if strings.Contains(err.Error(), "test-token") || strings.Contains(err.Error(), "\n") {
		t.Errorf("%q shows the token or is not one line", err)
	}
}

// A token Discord does not take is not tried again: the error names the
// setting, the file and the place of a new token (#3053).
func TestATokenDiscordDoesNotTake(t *testing.T) {
	r := newFakeREST(t)
	r.serve(t, whoami, "refused/rest-users-me-bad-token.json")
	d := testDriver(t, botID(t), r, newFakeGateway(t, payload(t, "bot/gw-01-READY.json")))
	d.identity.tokenFile = "config/discord-token"
	saysHow(t, d.CheckIdentity(context.Background()), "drivers.discord.token_file", "config/discord-token", "Reset Token")
	// A call made before Run says it too, so that who called can tell it
	// from a failure of its own (#3058).
	if _, err := d.OpenDirect(context.Background(), "1000000000000000001"); !surface.Unusable(err) {
		t.Errorf("a direct conversation with that token: %v", err)
	}

	// The token file of the desktop app's saved connection is bound to what
	// it holds: nobody is told to put another token there.
	d.identity.tokenFile = "config/desktop-integration-0123.token"
	err := d.CheckIdentity(context.Background())
	saysHow(t, err, "desktop app", "leave config/desktop-integration-0123.token as it is")
	if strings.Contains(err.Error(), "put the bot's current token") {
		t.Errorf("%q says to change a bound token file", err)
	}

	// A 401 that is not Discord's own, as of a proxy, may pass.
	r.serveJSON(t, whoami, http.StatusUnauthorized, map[string]any{})
	if err := d.CheckIdentity(context.Background()); err == nil || errors.Is(err, surface.ErrMisconfigured) {
		t.Fatalf("after a 401 without Discord's message: %v", err)
	}
}

// The gateway's close codes for the settings end Run with what to change;
// any other one, and one that comes after a session began, does not say
// that the settings are wrong for good (#3053). The refusal of a token is
// the captured one; the other codes come with no reason.
func TestGatewayRefusesTheSettings(t *testing.T) {
	refused := capture(t, "refused/gw-close-bad-token.json")["close"].(map[string]any)
	run := func(code int, before bool) error {
		t.Helper()
		r := newFakeREST(t)
		r.serve(t, whoami, "bot/rest-users-me.json")
		r.serve(t, "GET /applications/@me", "commands/rest-application.json")
		r.serve(t, "GET "+commandsKey(t), "commands/rest-commands-after.json")
		r.serve(t, "PUT "+commandsKey(t), "commands/rest-commands-set.json")
		g := newFakeGateway(t, payload(t, "bot/gw-01-READY.json"))
		g.closeWith = code
		if code == int(refused["code"].(float64)) {
			g.closeReason = refused["reason"].(string)
		}
		d := testDriver(t, botID(t), r, g)
		if before {
			d.session = time.Now()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := d.Run(ctx, newSink())
		if err == nil {
			t.Fatalf("close code %d: Run ended without an error", code)
		}
		return err
	}
	saysHow(t, run(int(refused["code"].(float64)), false), "drivers.discord.token_file", "Reset Token")
	saysHow(t, run(4014, false), "Message Content Intent", "Developer Portal")
	for _, code := range []int{4004, 4014} {
		if err := run(code, true); errors.Is(err, surface.ErrMisconfigured) {
			t.Errorf("close code %d after a session: %v", code, err)
		}
	}
	if err := run(4010, false); errors.Is(err, surface.ErrMisconfigured) {
		t.Errorf("close code 4010: %v", err)
	}
}

// Discord's refusals that a person can lift say how, and stay refusals.
func TestRefusalsSayWhatToDo(t *testing.T) {
	ctx := context.Background()
	r := newFakeREST(t)
	d := testDriver(t, 1, r, nil)
	conv := surface.Conversation{Channel: "1000000000000000002"}
	check := func(err error, want string) {
		t.Helper()
		if !errors.Is(err, surface.ErrRefused) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: want a refusal that says %q", err, want)
		}
	}
	get := "GET /channels/" + conv.Channel
	r.serve(t, get, "bot/rest-history-unknown-channel.json")
	_, err := d.Name(ctx, conv)
	check(err, "Copy Channel ID")
	r.serve(t, get, "history/rest-history-refused-thread.json")
	_, err = d.Name(ctx, conv)
	check(err, "View Channel")
	_, err = d.Name(ctx, surface.Conversation{Channel: "#general"})
	check(err, "is not an id")
	r.serve(t, "POST /channels/"+conv.Channel+"/threads", "second/rest-delete-thread-refused.json") // the same answer
	_, _, err = d.OpenThread(ctx, conv, "a title")
	check(err, "Create Public Threads")
}

func TestIDsAreChecked(t *testing.T) {
	d := testDriver(t, 1, newFakeREST(t), nil)
	for _, id := range []string{"#general", "general", "<channel id>", "0", "", "-1"} {
		if err := d.CheckChannelID(id); err == nil || !strings.Contains(err.Error(), "Copy Channel ID") {
			t.Errorf("channel %q: %v", id, err)
		}
		if err := d.CheckPersonID(id); err == nil || !strings.Contains(err.Error(), "Copy User ID") {
			t.Errorf("person %q: %v", id, err)
		}
	}
	if err := errors.Join(d.CheckChannelID("1000000000000000002"), d.CheckPersonID("1000000000000000003")); err != nil {
		t.Error(err)
	}
}

// A token file that others can read is used, with a warning.
func TestTokenFileModeIsWarnedOf(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := filepath.Join(dir, "discord-token")
	for mode, want := range map[os.FileMode]int{0o644: 1, 0o640: 1, 0o600: 0, 0o400: 0} {
		os.Remove(name)
		if err := os.WriteFile(name, []byte("test-token\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, mode); err != nil {
			t.Fatal(err)
		}
		d, err := New(root, []byte(`{"bot_id": "1000000000000000001", "token_file": "discord-token"}`))
		if err != nil {
			t.Fatalf("mode %o: %v", mode, err)
		}
		w := d.(surface.Warner).Warnings()
		if len(w) != want || want == 1 && (!strings.Contains(w[0], "config/discord-token") || !strings.Contains(w[0], "chmod 600")) {
			t.Errorf("mode %o: warnings %q", mode, w)
		}
	}
}
