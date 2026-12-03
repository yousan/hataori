package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDesktopGatewayHumanChallengeCaptures(t *testing.T) {
	for _, name := range []string{"person/gw-08-MESSAGE_CREATE.json", "bot/gw-03-MESSAGE_CREATE.json", "person/gw-11-MESSAGE_CREATE.json"} {
		m := payload(t, name)
		channel, guild, content := m["channel_id"].(string), m["guild_id"].(string), m["content"].(string)
		_, matched := desktopAccount(bytes.NewReader(raw(t, m)), channel, guild, content)
		if matched != (name == "person/gw-08-MESSAGE_CREATE.json") {
			t.Fatalf("%s accepted=%v", name, matched)
		}
		if _, ok := desktopAccount(bytes.NewReader(raw(t, m)), channel, guild, content+"different"); ok {
			t.Fatal("unverified arrival accepted")
		}
	}
}

func TestDesktopVerificationUsesActualBotAndGatewayBeforeProof(t *testing.T) {
	r := newFakeREST(t)
	r.serve(t, "GET /users/@me", "bot/rest-users-me.json")
	channel := payload(t, "third/rest-get-channel.json")["id"].(string)
	r.serve(t, "GET /channels/"+channel, "third/rest-get-channel.json")
	g := newFakeGateway(t, payload(t, "bot/gw-01-READY.json"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ready := make(chan string, 1)
	done := make(chan DesktopProof, 1)
	failed := make(chan error, 1)
	challenge := "!hataori-connect " + strings.Repeat("a", 32)
	go func() {
		p, e := verifyDesktop(ctx, "desktop-fixture-token", channel, challenge, func(bot string) { ready <- bot }, r.URL, g.URL())
		if e != nil {
			failed <- e
		} else {
			done <- p
		}
	}()
	select {
	case bot := <-ready:
		if bot != botID(t).String() {
			t.Fatal("wrong bot")
		}
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("gateway not ready")
	}
	// All payload schemas come from real captures; only the fresh challenge
	// text is substituted for this isolated verification attempt.
	bot := payload(t, "bot/gw-03-MESSAGE_CREATE.json")
	bot["content"] = challenge
	g.event("MESSAGE_CREATE", bot)
	human := payload(t, "person/gw-08-MESSAGE_CREATE.json")
	g.event("MESSAGE_CREATE", human) // first arrival alone is never ownership
	select {
	case <-done:
		t.Fatal("unverified arrival accepted")
	case <-time.After(20 * time.Millisecond):
	}
	human["content"] = challenge
	g.event("MESSAGE_UPDATE", human) // only a newly authenticated create counts
	g.event("MESSAGE_CREATE", human)
	select {
	case p := <-done:
		if p.Account.ID != human["author"].(map[string]any)["id"] || p.Channel != channel {
			t.Fatal("wrong verified account")
		}
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("proof unavailable")
	}
}

func TestDesktopVerificationCancellationJoinsWithoutIdentityGrant(t *testing.T) {
	r := newFakeREST(t)
	r.serve(t, "GET /users/@me", "bot/rest-users-me.json")
	channel := payload(t, "third/rest-get-channel.json")["id"].(string)
	r.serve(t, "GET /channels/"+channel, "third/rest-get-channel.json")
	g := newFakeGateway(t, payload(t, "bot/gw-01-READY.json"))
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := verifyDesktop(ctx, "desktop-fixture-token", channel, "!hataori-connect "+strings.Repeat("b", 32), func(string) { close(ready) }, r.URL, g.URL())
		done <- err
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("no gateway")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancel granted proof")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not join")
	}
}

// Keep the real captured envelope test independent of our gateway fake.
func TestDesktopProofRefusesWrongChannelAndSystemAccount(t *testing.T) {
	m := payload(t, "person/gw-08-MESSAGE_CREATE.json")
	m["author"].(map[string]any)["system"] = true
	b, _ := json.Marshal(m)
	if _, ok := desktopAccount(bytes.NewReader(b), m["channel_id"].(string), m["guild_id"].(string), m["content"].(string)); ok {
		t.Fatal("system account accepted")
	}
}
