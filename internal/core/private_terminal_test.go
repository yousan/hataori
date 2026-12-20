package core

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type changingPrivacyOwner struct {
	fakeOwner
	hidden atomic.Bool
}

func (o *changingPrivacyOwner) PrivateLink(context.Context, control.LinkRef) (bool, error) {
	return o.hidden.Load(), nil
}

type privacyTerminalRunner struct {
	Runner
	chunks chan control.TerminalChunk
}

func (r *privacyTerminalRunner) Terminal(ctx context.Context, _ int64, _ string, _ uint64) (<-chan control.TerminalChunk, error) {
	out := make(chan control.TerminalChunk)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case chunk := <-r.chunks:
				select {
				case out <- chunk:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

func TestTerminalRechecksPrivateConversationBeforeEachChunk(t *testing.T) {
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "terminal")
	privacy := &changingPrivacyOwner{}
	k.core.Owners["chat"] = privacy
	runner := &privacyTerminalRunner{Runner: k.core.Runner, chunks: make(chan control.TerminalChunk, 2)}
	k.core.Runner = runner
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	api := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: 999})
	out, err := api.Terminal(ctx, id, "run", 0)
	if err != nil {
		t.Fatal(err)
	}
	runner.chunks <- control.TerminalChunk{Run: "public", Pos: 1}
	select {
	case got := <-out:
		if got.Run != "public" {
			t.Fatalf("public %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no public chunk")
	}
	privacy.hidden.Store(true)
	runner.chunks <- control.TerminalChunk{Run: "private secret", Pos: 2}
	closedTerminal(t, out)
}

func TestTerminalRechecksPrivacyAfterJoiningReplacedChild(t *testing.T) {
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "terminal")
	sid := k.session(t, id)
	privacy := &changingPrivacyOwner{}
	k.core.Owners["chat"] = privacy
	runner := &heldTerminalRunner{Runner: k.core.Runner, calls: make(chan *heldTerminalChild, 4)}
	k.core.Runner = runner
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); runner.releaseAll() })
	api := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead, AsksIn: 999})
	out, err := api.Terminal(ctx, id, "run", 0)
	if err != nil {
		t.Fatal(err)
	}
	old := terminalChild(t, runner)
	if _, err := k.core.Store.DB.Exec(`INSERT INTO sessions (thread_id,agent,state,created_at,updated_at,spec) SELECT thread_id,agent,state,created_at,updated_at,spec FROM sessions WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	awaitTerminalSignal(t, old.canceled, "old child did not cancel for replacement")
	privacy.hidden.Store(true)
	old.finish()
	select {
	case next := <-runner.calls:
		next.finish()
		t.Fatal("replacement opened after privacy changed during join")
	case _, ok := <-out:
		if ok {
			t.Fatal("old child output escaped")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not end")
	}
}
