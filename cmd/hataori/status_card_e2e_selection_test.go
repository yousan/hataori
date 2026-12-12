package main

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// Status cards use the outbox's reserved presentation parts (linePart in
// chat/progress.go). Identify the row, never words an ordinary reply may use.
func isStatusCardPost(c fakesurface.Call) bool {
	if c.Op != fakesurface.OpPost {
		return false
	}
	_, part, ok := strings.Cut(c.Key, ".")
	if !ok {
		return false
	}
	part, _, _ = strings.Cut(part, "@")
	n, err := strconv.Atoi(part)
	return err == nil && n >= 1<<30
}

func nonCardCalls(calls []fakesurface.Call) []fakesurface.Call {
	cards := map[surface.MessageRef]bool{}
	for _, c := range calls {
		if isStatusCardPost(c) {
			cards[c.Ref] = true
		}
	}
	var out []fakesurface.Call
	for _, c := range calls {
		if !cards[c.Ref] {
			out = append(out, c)
		}
	}
	return out
}

func questionPost(calls []fakesurface.Call) (fakesurface.Call, bool) {
	for _, c := range nonCardCalls(calls) {
		if c.Op == fakesurface.OpPost && len(c.Message.Choices) > 0 {
			return c, true
		}
	}
	return fakesurface.Call{}, false
}

// A refused Stop may coincide with a timed render, but not a changed
// button, a stopping/final state, a replacement post or another message.
func sameRunningCardEdit(c, original fakesurface.Call) bool {
	return c.Op == fakesurface.OpEdit && c.Ref == original.Ref && c.Message.Quiet &&
		len(original.Message.Choices) == 1 && len(c.Message.Choices) == 1 && c.Message.Choices[0] == original.Message.Choices[0] &&
		strings.HasPrefix(c.Message.Text, "Now: ") && !strings.Contains(c.Message.Text, "Stopping the turn.")
}

func TestStatusCardRefusalAllowsOnlyTimedEdits(t *testing.T) {
	before := fakesurface.Call{Ref: surface.MessageRef{ID: "card"}, Message: surface.Message{Quiet: true, Choices: []surface.Choice{{Label: "Stop", Token: "stopturn:1#4"}}}}
	edit := before
	edit.Op, edit.Message.Text = fakesurface.OpEdit, "Now: wait · 0m 05s\nSteps: 1 · 0m 05s"
	if !sameRunningCardEdit(edit, before) {
		t.Fatal("a timed edit was taken for a Stop effect")
	}
	for _, change := range []func(*fakesurface.Call){
		func(c *fakesurface.Call) { c.Op = fakesurface.OpPost },
		func(c *fakesurface.Call) { c.Ref.ID = "other" },
		func(c *fakesurface.Call) { c.Message.Text = "Now: Stopping the turn." },
		func(c *fakesurface.Call) { c.Message.Text = "stopped · 1 steps · 0m 05s" },
		func(c *fakesurface.Call) { c.Message.Choices = nil },
		func(c *fakesurface.Call) {
			c.Message.Choices = []surface.Choice{{Label: "Stop", Token: "stopturn:1#5"}}
		},
		func(c *fakesurface.Call) { c.Message.Quiet = false },
	} {
		bad := edit
		change(&bad)
		if sameRunningCardEdit(bad, before) {
			t.Fatalf("a Stop or unrelated effect was hidden: %+v", bad)
		}
	}
}

func TestStatusCardSelectionPreservesOrdinaryMessages(t *testing.T) {
	card := fakesurface.Call{Op: fakesurface.OpPost, Key: "4.1073741824", Ref: surface.MessageRef{ID: "card"},
		Message: surface.Message{Text: "Now: Thinking", Choices: []surface.Choice{{Label: "Stop", Token: "stopturn:1#4"}}}}
	// Even card-like prose is an ordinary reply when its row is ordinary.
	reply := fakesurface.Call{Op: fakesurface.OpPost, Key: "5.0", Ref: surface.MessageRef{ID: "reply"}, Message: surface.Message{Text: "Now: Thinking"}}
	question := fakesurface.Call{Op: fakesurface.OpPost, Key: "6.0", Ref: surface.MessageRef{ID: "question"},
		Message: surface.Message{Text: "Question", Choices: []surface.Choice{{Label: "one"}, {Label: "two"}}}}
	edit := card
	edit.Op, edit.Key = fakesurface.OpEdit, ""
	got := nonCardCalls([]fakesurface.Call{card, reply, edit, question})
	if len(got) != 2 || got[0].Ref != reply.Ref || got[1].Ref != question.Ref {
		t.Fatalf("ordinary messages changed: %+v", got)
	}
	q, ok := questionPost([]fakesurface.Call{card, reply, edit, question})
	if !ok || q.Ref != question.Ref || len(q.Message.Choices) != 2 {
		t.Fatalf("selected the wrong question: %+v, %v", q, ok)
	}
	// Do not select by the expected choice count: a malformed question must
	// still reach the E2E assertion, rather than being silently skipped.
	question.Message.Choices = question.Message.Choices[:1]
	q, ok = questionPost([]fakesurface.Call{card, question})
	if !ok || q.Ref != question.Ref || len(q.Message.Choices) != 1 {
		t.Fatal("the malformed question was hidden")
	}
}
