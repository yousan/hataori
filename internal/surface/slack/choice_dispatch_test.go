package slack

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

func TestDispatchChoicePreservesPresses(t *testing.T) {
	// Normalized domain facts, not invented service payloads. Thread IDs and
	// message IDs deliberately differ to detect a lost or substituted target.
	conversations := []surface.Conversation{
		{Channel: "channel", Thread: "channel-root"},
		{Channel: "channel"},
		{Channel: "direct", Thread: "direct-root"},
		{Channel: "direct"},
	}
	for _, conv := range conversations {
		t.Run(conv.Channel+"/"+conv.Thread, func(t *testing.T) {
			press := choicePress{
				Author: surface.Author{Kind: surface.Person, ID: "actor-one", Name: "First actor"},
				Ref:    surface.MessageRef{Conv: conv, ID: "exact-message"},
				Token:  " \t選択:e\u0301/é🧵\nopaque ",
			}
			var got []surface.Selection
			choose := func(selection surface.Selection) { got = append(got, selection) }
			presses := []choicePress{press, press, press}
			presses[2].Author = surface.Author{Kind: surface.Person, ID: "actor-two", Name: "Second actor"}
			for i, fact := range presses {
				dispatchChoice(context.Background(), fact, choose)
				if len(got) != i+1 {
					t.Fatalf("after press %d: got %d callbacks, want %d", i+1, len(got), i+1)
				}
				want := surface.Selection{Author: fact.Author, Ref: fact.Ref, Token: fact.Token, Tokens: []string{fact.Token}}
				if !reflect.DeepEqual(got[i], want) {
					t.Fatalf("selection = %#v, want %#v", got[i], want)
				}
			}
		})
	}
}

func TestDispatchChoiceRejectsIncompletePress(t *testing.T) {
	valid := choicePress{
		Author: surface.Author{Kind: surface.Person, ID: "actor"},
		Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "root"}, ID: "message"},
		Token:  "opaque",
	}
	for _, tc := range []struct {
		name   string
		change func(*choicePress)
	}{
		{"empty fact", func(p *choicePress) { *p = choicePress{} }},
		{"missing author", func(p *choicePress) { p.Author = surface.Author{} }},
		{"missing author ID", func(p *choicePress) { p.Author.ID = "" }},
		{"negative author kind", func(p *choicePress) { p.Author.Kind = -1 }},
		{"unknown author kind", func(p *choicePress) { p.Author.Kind = surface.Webhook + 1 }},
		{"missing message", func(p *choicePress) { p.Ref = surface.MessageRef{} }},
		{"missing message ID", func(p *choicePress) { p.Ref.ID = "" }},
		{"missing target", func(p *choicePress) { p.Ref.Conv = surface.Conversation{} }},
		{"thread without channel", func(p *choicePress) { p.Ref.Conv.Channel = "" }},
		{"empty token", func(p *choicePress) { p.Token = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			press := valid
			tc.change(&press)
			calls := 0
			dispatchChoice(context.Background(), press, func(surface.Selection) { calls++ })
			if calls != 0 {
				t.Fatalf("incomplete fact invoked sink %d times", calls)
			}
		})
	}
	// A missing callback cannot admit a press.
	dispatchChoice(context.Background(), valid, nil)
}

func TestDispatchChoiceCancellation(t *testing.T) {
	press := choicePress{
		Author: surface.Author{ID: "actor"},
		Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "direct"}, ID: "message"},
		Token:  "opaque",
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, end := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer end()
	for _, ctx := range []context.Context{canceled, expired} {
		calls := 0
		dispatchChoice(ctx, press, func(surface.Selection) { calls++ })
		if calls != 0 {
			t.Fatalf("cancellation before admission invoked sink %d times", calls)
		}
	}

	ctx, cancelDuringCallback := context.WithCancel(context.Background())
	defer cancelDuringCallback()
	calls := 0
	returned := false
	dispatchChoice(ctx, press, func(surface.Selection) {
		calls++
		cancelDuringCallback()
		returned = true
	})
	if calls != 1 || !returned {
		t.Fatalf("dispatch did not complete its single synchronous call: calls=%d, returned=%v", calls, returned)
	}
	dispatchChoice(ctx, press, func(surface.Selection) { calls++ })
	if calls != 1 {
		t.Fatalf("canceled subsequent press invoked sink: calls=%d", calls)
	}
}

func TestDispatchChoiceDoesNotAuthorizeActors(t *testing.T) {
	for _, kind := range []surface.AuthorKind{surface.Person, surface.Bot, surface.Webhook} {
		press := choicePress{
			Author: surface.Author{Kind: kind, ID: "normalized-actor"},
			Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "message"},
			Token:  " ", // Tokens are opaque, including whitespace.
		}
		calls := 0
		dispatchChoice(context.Background(), press, func(got surface.Selection) {
			calls++
			if got.Author != press.Author || got.Token != press.Token {
				t.Fatalf("normalized actor/token changed: %#v", got)
			}
		})
		if calls != 1 {
			t.Fatalf("author kind %d: calls=%d, want 1", kind, calls)
		}
	}
}
