package main

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
)

type desktopLocalOwner struct{ state *desktopstate.State }

func (o desktopLocalOwner) NewThread(ctx context.Context, scope, key, _ string) (control.LinkRef, bool, error) {
	var request desktopDraft
	if scope != desktopLocalScope || !desktopstate.ValidLocalKey(key) {
		return control.LinkRef{}, false, errors.New("desktop: invalid local task identity")
	}
	if err := o.state.LocalRecord(ctx, "request:"+key, &request); err != nil || request.Key != key {
		return control.LinkRef{}, false, errors.New("desktop: no saved local request")
	}
	// The private receipt proves this client's local conversation, including
	// recovery of an earlier open; the boolean is ownership, not novelty.
	return control.LinkRef{Client: desktopLocalClient, Channel: scope, Thread: key}, true, nil
}

type desktopWorkspaces struct {
	core.Workspaces
	state *desktopstate.State
	store *store.Store
}

func (w desktopWorkspaces) local(ctx context.Context, id control.ThreadID) (desktopstate.LocalWorkspace, bool, error) {
	var scope, key, repo string
	err := w.store.DB.QueryRowContext(ctx, `SELECT scope,repo FROM threads WHERE id=?`, int64(id)).Scan(&scope, &repo)
	if err != nil {
		return desktopstate.LocalWorkspace{}, true, err
	}
	if scope != desktopLocalScope || repo != "" {
		return desktopstate.LocalWorkspace{}, false, nil
	}
	if err := w.store.DB.QueryRowContext(ctx, `SELECT thread FROM links WHERE thread_id=? AND client=? AND channel=?`, int64(id), desktopLocalClient, desktopLocalScope).Scan(&key); err != nil {
		return desktopstate.LocalWorkspace{}, true, err
	}
	var p desktopstate.LocalWorkspace
	err = w.state.LocalRecord(ctx, "workspace:"+key, &p)
	return p, true, err
}

// Make binds an explicitly approved existing local folder or an app-owned
// directory to this new task. The identity is recorded before publishing that
// binding to the runner. There is no clone, git init, reset, move or deletion.
func (w desktopWorkspaces) Make(ctx context.Context, id control.ThreadID, repo string, placed func(core.Placement) error) (string, error) {
	if repo != "" {
		return w.Workspaces.Make(ctx, id, repo, placed)
	}
	p, local, err := w.local(ctx, id)
	if err != nil || !local {
		return "", errors.New("desktop: no approved local workspace")
	}
	if err := p.Verify(); err != nil {
		return "", err
	}
	if placed != nil {
		if err := placed(core.Placement{Dir: p.Path, Dev: p.Device, Inode: p.Inode}); err != nil {
			return "", err
		}
	}
	return p.Path, nil
}

func (w desktopWorkspaces) Adopt(ctx context.Context, id control.ThreadID, proof core.Placement) (string, bool, error) {
	p, local, err := w.local(ctx, id)
	if !local {
		return w.Workspaces.Adopt(ctx, id, proof)
	}
	if err != nil {
		return "", false, err
	}
	if proof.Dir != p.Path || proof.Dev != p.Device || proof.Inode != p.Inode {
		return "", false, errors.New("desktop: local placement identity changed")
	}
	if err := p.Verify(); err != nil {
		return "", false, err
	}
	return p.Path, true, nil
}

type desktopRemover struct {
	core.Remover
	state *desktopstate.State
}

func (r desktopRemover) Remove(ctx context.Context, path string) (string, error) {
	local, err := r.state.IsLocalWorkspace(ctx, path)
	if err != nil || local {
		return "", errors.New("desktop: local working files are retained; removal is unavailable")
	}
	return r.Remover.Remove(ctx, path)
}

func configureDesktopLocalTasks(ctx context.Context, root string, c *core.Core, r *runner.Runner) (func(), error) {
	s, err := desktopstate.Open(ctx, root)
	if err != nil {
		return nil, err
	}
	c.Owners[desktopLocalClient] = desktopLocalOwner{state: s}
	c.Workspaces = desktopWorkspaces{Workspaces: c.Workspaces, state: s, store: c.Store}
	c.Remover = desktopRemover{Remover: c.Remover, state: s}
	prior := r.PrepareSpec
	r.PrepareSpec = func(ctx context.Context, session int64, spec agent.Spec) (agent.Spec, error) {
		if prior != nil {
			var err error
			spec, err = prior(ctx, session, spec)
			if err != nil {
				return spec, err
			}
		}
		var scope, repo string
		var thread control.ThreadID
		if err := c.Store.DB.QueryRowContext(ctx, `SELECT t.id,t.scope,t.repo FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE s.id=?`, session).Scan(&thread, &scope, &repo); err != nil {
			return spec, err
		}
		if scope != desktopLocalScope {
			return spec, nil
		}
		spec.Approvals = agent.AskInChat
		if repo == "" {
			p, local, err := (desktopWorkspaces{state: s, store: c.Store}).local(ctx, thread)
			if err != nil || !local || p.Path != spec.Dir {
				return spec, errors.New("desktop: unrecognized local working directory")
			}
			if err := p.Verify(); err != nil {
				return spec, err
			}
		}
		return spec, nil
	}
	return func() { s.Close() }, nil
}

// Throwaway change for #2103: must fail the desktop source preflight.
