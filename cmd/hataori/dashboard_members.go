package main

import (
	"context"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/dashboardsetup"
)

// This composes the shared decision/grant service with browser-only read APIs.
// Native and the ordinary owner callback keep their existing authority paths.
func configureDashboardMembers(c *core.Core, d *dashboard.Server) {
	s, ok := c.Setup.(*dashboardsetup.Service)
	if !ok || d == nil {
		return
	}
	s.GrantReady = d.MemberReady
	s.GrantWait = d.WaitMemberReady
	d.MemberFor = func(ctx context.Context, g control.DashboardGrant, way control.Way) (control.API, bool) {
		check := func(ctx context.Context) error { return s.VerifyGrant(ctx, g, way) }
		if check(ctx) != nil {
			return nil, false
		}
		a := c.As(control.Caller{Principal: control.Principal(g.Requester), Scopes: []string{g.Scope}, May: control.OpRead, Via: "dashboard"})
		return &currentMemberAPI{API: a, check: check}, true
	}
	d.MayDecide = func(ctx context.Context, person string) bool {
		return s.Authorize(ctx, control.Caller{Principal: control.Principal(person)}) == nil
	}
	d.MemberDecision = func(ctx context.Context, person string, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
		return c.As(control.Caller{Principal: control.Principal(person), May: control.OpDashboardDecision, Via: "dashboard"}).DashboardSetup(ctx, r)
	}
}

type currentMemberAPI struct {
	control.API
	check func(context.Context) error
}

// Existing long reads recheck before each event/chunk, so revocation cannot
// leave a cached stream forwarding new private data without another request.
func (a *currentMemberAPI) Events(ctx context.Context, f control.Filter, after uint64) (<-chan control.Event, error) {
	if e := a.check(ctx); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(ctx)
	in, e := a.API.Events(ctx, f, after)
	if e != nil {
		cancel()
		return nil, e
	}
	out := make(chan control.Event)
	go func() {
		defer cancel()
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case v, ok := <-in:
				if !ok || a.check(ctx) != nil {
					return
				}
				select {
				case out <- v:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
func (a *currentMemberAPI) Terminal(ctx context.Context, id control.ThreadID, run string, after uint64) (<-chan control.TerminalChunk, error) {
	if e := a.check(ctx); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(ctx)
	in, e := a.API.Terminal(ctx, id, run, after)
	if e != nil {
		cancel()
		return nil, e
	}
	out := make(chan control.TerminalChunk)
	go func() {
		defer cancel()
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case v, ok := <-in:
				if !ok || a.check(ctx) != nil {
					return
				}
				select {
				case out <- v:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
