package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
)

func configureDashboardAccessNotices(c *core.Core, fronts []*chat.FrontEnd) {
	s, ok := c.Setup.(*dashboardsetup.Service)
	if !ok {
		return
	}
	s.Notify = func(ctx context.Context, n dashboardsetup.AccessNotice) string {
		client, id, ok := people.Split(n.OwnerIdentity)
		if !ok {
			return "owner_unreachable"
		}
		var driver surface.Driver
		for _, f := range fronts {
			if f.Name == client {
				driver = f.Driver
				break
			}
		}
		if driver == nil {
			return "owner_unreachable"
		}
		for _, v := range []string{n.Owner, n.OwnerIdentity, n.Requester, n.Identity, n.Scope, n.Route, n.Reference, n.Version} {
			if len(v) > 256 {
				return "not_delivered"
			}
		}
		text := fmt.Sprintf("Pending dashboard access request\nRequester: %q\nDistinct surface identity: %q\nRequested scope: %q\nRoute: %s\nRequest: %s\nVersion: %s\nNotification only; no permission was granted. Review this exact reference/version privately with request-review, then approve or deny; use revoke to withdraw approval.", n.Requester, n.Identity, n.Scope, n.Route, n.Reference, n.Version)
		if len(text) > 1800 {
			return "not_delivered"
		}
		if s.AuthorizeAccessNotice(ctx, n) != nil {
			return "owner_unreachable"
		}
		conv, e := driver.OpenDirect(ctx, id)
		if e != nil {
			return "owner_unreachable"
		}
		if s.AuthorizeAccessNotice(ctx, n) != nil {
			return "not_delivered"
		}
		ref, e := driver.Post(ctx, conv, "dashboard-request:"+n.Reference+":"+n.Version, surface.Message{Text: text})
		if e == nil {
			return "delivered"
		}
		// A partial post or generic transport error can mean delivered-but-unacknowledged.
		// Persist only this fixed outcome, never the service's secret-bearing error.
		if ref.ID != "" || !errors.Is(e, surface.ErrRefused) {
			return "delivery_unknown"
		}
		return "not_delivered"
	}
}
