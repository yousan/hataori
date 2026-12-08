package main

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/hostterm"
	"github.com/yousan/hataori/internal/plugin"
	"github.com/yousan/hataori/internal/supervisor"
)

// daemonHooks is what a test changes in the daemon of the instance at one
// root. Each field is nil unless a test sets it. Hooks are kept per root,
// not in package variables, so that tests of instances at other roots run
// in the same process at the same time and never see them.
type daemonHooks struct {
	// core is given the daemon's core, so that the test can call it as an
	// in-process client such as a chat front end.
	core func(*core.Core)
	// sessions is given the daemon's supervisors, so that the test can
	// start a conversation as a chat front end would.
	sessions func(*supervisor.Sessions)
	// waker sees each supervisor's waker before it runs, for a clock of
	// the test's own.
	waker func(*supervisor.Waker)
	// frontEnd sees each front end before it runs, for a clock of the
	// test's own.
	frontEnd func(*chat.FrontEnd)
	// supervisor is given what issues a supervisor's token for a scope,
	// and what revokes one.
	supervisor func(issue func(scope string) (string, error), revoke func(token string))
	// plugin is given what issues a token for a plugin of the config, by
	// its id, and what revokes one, as the runner issues one at each start.
	plugin func(issue func(id string) (string, error), revoke func(token string))
	// runner sees the plugin runner before it starts, for limits of the
	// test's own.
	runner func(*plugin.Runner)
	// dashboard changes the dashboard's Caller.
	dashboard func(*control.Caller)
	// dashboardServer sees the dashboard server once it listens, with the
	// address of its loopback listener ("" when it has none), before the
	// control socket serves.
	dashboardServer func(s *dashboard.Server, local string)
	// dashboardNow is the dashboard server's clock.
	dashboardNow func() time.Time
	// hostTerms changes how the daemon lists the host's terminals, such as
	// to read a tmux server of the test's own.
	hostTerms func(*hostterm.Lister)
	// hostTermsSource is what the daemon lists the host's terminals from
	// instead of tmux and the process table, such as a list the test
	// changes as it goes.
	hostTermsSource core.HostTerms
	// hostInputSource is what the daemon types into host panes with
	// instead of tmux.
	hostInputSource core.HostInput
	// tmuxServer gives the arguments that name the tmux server the windows
	// hataori starts are made on, such as a server of the test's own,
	// instead of the default one.
	tmuxServer func() []string
	// tmuxProgram is the tmux program the windows hataori starts are made
	// and run with, such as one that records its arguments.
	tmuxProgram func() string
}

// rootHooks holds the hooks tests set, by the cleaned absolute path of
// the instance root. Outside tests it stays empty.
var rootHooks sync.Map // string → *daemonHooks

// hooksKey is the key of the instance at root in rootHooks.
func hooksKey(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return filepath.Clean(root)
}

// hooksFor gives a copy of the hooks a test set for the instance at root,
// none when it set none. They are read each time they are used, so that a
// hook a test sets after the daemon started is seen where it would be.
func hooksFor(root string) daemonHooks {
	if h, ok := rootHooks.Load(hooksKey(root)); ok {
		return *h.(*daemonHooks)
	}
	return daemonHooks{}
}
