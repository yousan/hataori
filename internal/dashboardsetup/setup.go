// Package dashboardsetup implements the common authenticated local setup path.
// Applied changes are version-bound configuration overlays in the instance
// store: the original configuration is never overwritten, even by a racing
// external editor. Only an exact matching source version is projected at start.
package dashboardsetup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
)

const DefaultListen = "127.0.0.1:7466"

// Service never opens a listener or restarts an instance. Read must reread this
// instance's private source config; Ready observes the actual selected server.
type Service struct {
	Store      *store.Store
	Read       func() ([]byte, error)
	Ready      func(listen string) bool
	Now        func() time.Time
	Notify     func(context.Context, AccessNotice) string
	GrantReady func(control.Way) bool
	// GrantWait waits, bounded, for the listener of a way to start serving
	// and reports whether it is. A request-resume calls it, without the
	// service lock, when an approval is current but GrantReady is false.
	GrantWait func(context.Context, control.Way) bool
	mu        sync.Mutex
	grantMu   sync.Mutex
	// Failed invalidations remain denied until their durable write succeeds.
	// These are non-bearer descriptors, never links or session credentials.
	invalidGrants map[control.DashboardGrant]struct{}
}

func authorize(data []byte, caller control.Caller) error {
	cfg, err := instance.ParseConfig(data)
	if err != nil {
		return errors.New("dashboard setup: current configuration unavailable")
	}
	if cfg.People == nil || caller.Principal == "" || string(caller.Principal) != cfg.People.Owner() {
		return control.ErrForbidden
	}
	if caller.From != "" {
		name, _ := cfg.People.Resolve(caller.From)
		if name != string(caller.Principal) {
			return control.ErrForbidden
		}
	}
	return nil
}

func (s *Service) Authorize(_ context.Context, caller control.Caller) error {
	data, err := s.Read()
	if err != nil {
		return errors.New("dashboard setup: current configuration unavailable")
	}
	return authorize(data, caller)
}

func planOf(p store.DashboardSetup) instance.LocalDashboardPlan {
	return instance.LocalDashboardPlan{BaseVersion: p.BaseVersion, Version: p.Version, Listen: p.Listen, Change: p.Change}
}

// Effective projects the latest explicitly applied intent only for the exact
// source version and still-current requester. An edit invalidates the overlay,
// preserving all original settings. It is read at daemon startup, not by help.
func Effective(ctx context.Context, st *store.Store, data []byte) ([]byte, error) {
	p, err := st.AppliedDashboardSetup(ctx)
	if store.IsMissingDashboardSetup(err) {
		return data, nil
	}
	if err != nil {
		return nil, err
	}
	if authorize(data, control.Caller{Principal: control.Principal(p.Requester), From: p.Identity}) != nil {
		return data, nil
	}
	out, err := instance.RenderLocalDashboard(data, planOf(p))
	if errors.Is(err, instance.ErrLocalSetupConflict) || errors.Is(err, instance.ErrLocalSetupInvalid) {
		return data, nil
	}
	return out, err
}

func (s *Service) Handle(ctx context.Context, caller control.Caller, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	if control.DashboardDecisionAction(r.Action) {
		return s.handleDecision(ctx, caller, r)
	}
	if control.DashboardAccessAction(r.Action) {
		return s.handleAccess(ctx, caller, r)
	}
	if !caller.May.Has(control.OpSetup) {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.Read()
	if err != nil {
		return control.DashboardSetupStatus{}, errors.New("dashboard setup: current configuration unavailable")
	}
	if err := authorize(data, caller); err != nil {
		return control.DashboardSetupStatus{}, err
	}
	if r.Action == "help" {
		return control.DashboardSetupStatus{State: "instructions_shown", Message: "Plan local-only dashboard setup, inspect its reference and version, then explicitly apply that exact version. Apply saves an exact-source-version loopback setting in instance state; it does not edit config/hataori.json or start a listener. Ask the operator to restart, then resume the same reference. Alternatively merge the proposed loopback listen value into config/hataori.json, preserving all other settings, restart and resume. Any source-file edit invalidates a state-based override. No dashboard or settings page is needed."}, nil
	}
	var p store.DashboardSetup
	if r.Action == "plan" {
		if r.Key == "" || len(r.Key) > 256 {
			return control.DashboardSetupStatus{}, errors.New("dashboard setup: a bounded request key is required")
		}
		listen := r.Listen
		effective, err := Effective(ctx, s.Store, data)
		if err != nil {
			return control.DashboardSetupStatus{}, err
		}
		cfg, err := instance.ParseConfig(effective)
		if err != nil {
			return control.DashboardSetupStatus{}, instance.ErrLocalSetupInvalid
		}
		current := ""
		if cfg.Dashboard != nil && cfg.Dashboard.Local != nil {
			current = cfg.Dashboard.Local.Listen
			if current == "" {
				current = DefaultListen
			}
		}
		if listen == "" {
			listen = current
			if listen == "" {
				listen = DefaultListen
			}
		}
		if current != "" && current != listen {
			return control.DashboardSetupStatus{}, instance.ErrLocalSetupConflict
		}
		plan, err := instance.PlanLocalDashboard(data, listen)
		if err != nil {
			return control.DashboardSetupStatus{}, err
		}
		key := sha256.Sum256([]byte("dashboard-setup-request\x00" + r.Key))
		p, err = s.Store.PutDashboardSetup(ctx, store.DashboardSetup{Requester: string(caller.Principal), Identity: caller.From, Key: hex.EncodeToString(key[:]), BaseVersion: plan.BaseVersion, Version: plan.Version, Listen: plan.Listen, Change: plan.Change})
		if err != nil {
			return control.DashboardSetupStatus{}, err
		}
	} else {
		switch r.Action {
		case "apply", "status", "resume", "cancel":
		default:
			return control.DashboardSetupStatus{}, errors.New("dashboard setup: unknown action")
		}
		if r.Reference == "" && (r.Action == "status" || r.Action == "resume") {
			p, err = s.Store.LatestDashboardSetup(ctx, string(caller.Principal), caller.From)
		} else {
			p, err = s.Store.DashboardSetup(ctx, r.Reference)
		}
		if store.IsMissingDashboardSetup(err) {
			return control.DashboardSetupStatus{}, control.ErrForbidden
		}
		if err != nil {
			return control.DashboardSetupStatus{}, err
		}
		if p.Requester != string(caller.Principal) || caller.From != "" && p.Identity != caller.From {
			return control.DashboardSetupStatus{}, control.ErrForbidden
		}
		if r.Action == "apply" || r.Action == "cancel" {
			if r.Version == "" || r.Version != p.Version || p.Cancelled {
				return control.DashboardSetupStatus{}, instance.ErrLocalSetupConflict
			}
			if r.Action == "apply" {
				effective, e := Effective(ctx, s.Store, data)
				if e != nil {
					return control.DashboardSetupStatus{}, e
				}
				if _, e = instance.PlanLocalDashboard(effective, p.Listen); e != nil {
					return control.DashboardSetupStatus{}, e
				}
				if _, err := instance.RenderLocalDashboard(data, planOf(p)); err != nil {
					return control.DashboardSetupStatus{}, err
				}
				// Compare again immediately before committing. Even a later edit
				// cannot be overwritten: projection requires the original version.
				now, e := s.Read()
				if e != nil {
					return control.DashboardSetupStatus{}, errors.New("dashboard setup: current configuration unavailable")
				}
				if e = authorize(now, caller); e != nil {
					return control.DashboardSetupStatus{}, e
				}
				if _, e = instance.RenderLocalDashboard(now, planOf(p)); e != nil {
					return control.DashboardSetupStatus{}, e
				}
			}
			if err = s.Store.SetDashboardSetup(ctx, p.Reference, p.Version, r.Action == "cancel"); err != nil {
				return control.DashboardSetupStatus{}, err
			}
			p, err = s.Store.DashboardSetup(ctx, p.Reference)
			if err != nil {
				return control.DashboardSetupStatus{}, err
			}
		}
	}
	// Status is freshly observed after mutations as well as on resume.
	data, err = s.Read()
	if err != nil {
		return control.DashboardSetupStatus{}, errors.New("dashboard setup: current configuration unavailable")
	}
	if err = authorize(data, caller); err != nil {
		return control.DashboardSetupStatus{}, err
	}
	return s.status(data, p), nil
}

func (s *Service) status(data []byte, p store.DashboardSetup) control.DashboardSetupStatus {
	out := control.DashboardSetupStatus{Reference: p.Reference, Version: p.Version, Listen: p.Listen, Change: p.Change, Applied: p.Applied, State: "requested", Message: "Inspect this loopback-only plan, then apply its exact reference/version. Or add the same listen value to config/hataori.json without changing other settings, restart and resume this reference."}
	if p.Cancelled {
		out.State = "cancelled"
		out.Message = "Continuation cancelled. Any already applied setting is retained; cancellation does not undo configuration."
		return out
	}
	cfg, err := instance.ParseConfig(data)
	configured := false
	if err == nil && cfg.Dashboard != nil && cfg.Dashboard.Local != nil {
		listen := cfg.Dashboard.Local.Listen
		if listen == "" {
			listen = DefaultListen
		}
		configured = listen == p.Listen
	}
	_, matches := instance.RenderLocalDashboard(data, planOf(p))
	if matches != nil && !configured {
		out.State = "conflict"
		out.Message = "Source configuration changed. Nothing is overwritten; inspect a fresh plan."
		return out
	}
	if p.Applied && matches == nil || configured {
		out.Applied = true
		out.RestartRequired = true
		out.State = "restart_required"
		out.Message = "The local setting is applied or present in config. Ask the operator to restart, then resume; no running listener has been verified. Source-file edits invalidate state-based settings."
		if s.Ready != nil && s.Ready(p.Listen) {
			out.Ready = true
			out.RestartRequired = false
			out.State = "ready"
			out.Message = "The selected running loopback listener was observed. Resume can now request your personal sign-in link after another access/listener check."
		}
	}
	return out
}
