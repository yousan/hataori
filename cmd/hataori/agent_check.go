package main

import (
	"context"
	"log/slog"
	"sync"

	"github.com/yousan/hataori/internal/agent"
)

// startAgentCheck looks, beside the start, at whether each configured agent
// can run on this machine, and logs one line with what to correct for each
// that cannot: else it is found out in the first thread. It stops nothing:
// other agents, other machines and a login from chat may still work. What it
// cannot establish it does not report. The function returned waits for it.
func startAgentCheck(ctx context.Context, adapters map[string]agent.Adapter, log *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for name, ad := range adapters {
		wg.Go(func() {
			h, err := ad.Probe(ctx, agent.Spec{})
			switch {
			case ctx.Err() != nil:
			case err != nil || h.Unknown:
				log.Debug("whether the agent is installed and logged in could not be read", "agent", name, "detail", h.Detail, "err", err)
			case !h.Installed || !h.LoggedIn:
				fix := h.Detail
				if a, ok := ad.(agent.Advisor); ok {
					fix = a.Advice(h)
				}
				log.Error("threads with this agent cannot start on this machine until this is corrected", "agent", name, "err", fix)
			}
		})
	}
	return func() { cancel(); wg.Wait() }
}
