package main

import (
	"cmp"
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/forge"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/workspace"
)

// scopeFallback is the core's form of a scope's worker fallback (#2144);
// nil when the scope names none.
func scopeFallback(s instance.Scope) *core.ScopeFallback {
	if s.Fallback == nil {
		return nil
	}
	return &core.ScopeFallback{Agent: s.Fallback.Agent, Model: s.Fallback.Model, Effort: s.Fallback.Effort}
}

// fallbackFacts tells, for the handoff of a thread that moves to its scope's
// fallback agent, the branch its workspace has checked out, its head commit
// and the open pull request of that branch, as one of forges finds it. It
// reads only a workspace on this machine; a fact it cannot tell is left
// out.
func fallbackFacts(maker workspace.Maker, forges map[string]forge.Forge, lg *slog.Logger) func(context.Context, core.FallbackThread) handoff.Facts {
	return func(ctx context.Context, t core.FallbackThread) handoff.Facts {
		var facts handoff.Facts
		if t.Dir == "" || t.Machine != store.LocalMachine {
			return facts
		}
		if st, err := maker.State(ctx, t.Dir); err != nil {
			lg.Warn("worker fallback: workspace state", "thread", int64(t.ID), "err", err)
		} else {
			facts.Branch = st.Branch
		}
		if h := workspace.ObserveTurnHead(ctx, t.Dir); h.State == workspace.TurnHeadKnown {
			facts.Head = h.Head
		}
		if facts.Branch == "" || t.Repo == "" {
			return facts
		}
		for name, f := range forges {
			repo, ok := f.Serves(t.Repo)
			if !ok {
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			pulls, err := f.Pulls(rctx, repo, forge.Open)
			cancel()
			if err != nil {
				lg.Warn("worker fallback: pull requests", "thread", int64(t.ID), "forge", name, "err", err)
				continue
			}
			for _, p := range pulls.Items {
				if p.Branch == facts.Branch {
					facts.PullRequest = cmp.Or(p.URL, "#"+strconv.Itoa(p.Number))
					facts.PRState = p.State
					return facts
				}
			}
		}
		return facts
	}
}
