package runner

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// The adapter intentionally refuses before producing a launch command. This
// regression starts no host, shell, terminal or provider, even without the fix.
type preparedAdapter struct {
	agent.Adapter
	specs []agent.Spec
}

func (a *preparedAdapter) Launch(s agent.Spec) (agent.Launch, error) {
	a.specs = append(a.specs, s)
	return agent.Launch{}, errors.New("inert fixture launch refusal")
}

func TestPrepareSpecNarrowsBeforeAdapterAndRefusesBeforeLaunch(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		st, c, r, err := build(t.TempDir(), options{}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		ad := &preparedAdapter{Adapter: r.Adapters["fake"]}
		r.Adapters["fake"] = ad
		called := 0
		r.PrepareSpec = func(ctx context.Context, id int64, s agent.Spec) (agent.Spec, error) {
			called++
			if id == 0 || ctx.Err() != nil {
				t.Fatal("wrong session/context")
			}
			if refuse {
				return s, errors.New("selected directory identity changed")
			}
			s.Approvals = agent.AskInChat
			return s, nil
		}
		_, _ = owner(c).Start(context.Background(), control.StartRequest{Scope: "s", Key: "local-spec", Thread: "fixture", Input: control.Input{Text: "inert request"}})
		if called != 1 {
			t.Fatal("spec policy bypassed", called)
		}
		if refuse {
			if len(ad.specs) != 0 {
				t.Fatal("refusal still called adapter")
			}
		} else if len(ad.specs) != 1 || ad.specs[0].Approvals != agent.AskInChat {
			t.Fatal("adapter missed narrowed spec", ad.specs)
		}
		r.Close()
		st.Close()
	}
}
