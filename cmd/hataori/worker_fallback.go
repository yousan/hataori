package main

import (
	"cmp"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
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
// fallback agent or that its owner switches to another agent, the branch its workspace has checked out, its head commit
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
			lg.Warn("handoff: workspace state", "thread", int64(t.ID), "err", err)
		} else {
			facts.Branch = st.Branch
		}
		if h := workspace.ObserveTurnHead(ctx, t.Dir); h.State == workspace.TurnHeadKnown {
			facts.Head = h.Head
		}
		if facts.Branch == "" || t.Repo == "" {
			return facts
		}
		if url, state, ok := ownPull(ctx, forges, t.Repo, facts.Branch, lg, t.ID); ok {
			facts.PullRequest, facts.PRState = url, state
		}
		return facts
	}
}

// ownPull finds the open pull request of branch in the repository at
// address, as one of forges serves it. It takes only a pull request whose
// head branch is in that repository itself: anyone may open one from a fork
// with the same branch name, and its text is not the thread's own work. A
// pull request whose head repository the forge does not tell is left out.
func ownPull(ctx context.Context, forges map[string]forge.Forge, address, branch string, lg *slog.Logger, thread control.ThreadID) (url, state string, ok bool) {
	for name, f := range forges {
		repo, served := f.Serves(address)
		if !served {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		pulls, err := f.Pulls(rctx, repo, forge.Open)
		cancel()
		if err != nil {
			lg.Warn("handoff: pull requests", "thread", int64(thread), "forge", name, "err", err)
			continue
		}
		for _, p := range pulls.Items {
			if p.Branch == branch && strings.EqualFold(p.HeadRepo, repo.Owner+"/"+repo.Name) {
				return cmp.Or(p.URL, "#"+strconv.Itoa(p.Number)), p.State, true
			}
		}
	}
	return "", "", false
}
