package runner

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// UncheckedCLI is what the owner is told when a configured CLI is a version
// this build has no captures of: it is used all the same, and may start or
// print in a way this build does not read. Checked is the newest version this
// build has captures of. It is data only: the chat side picks and formats the text in the
// owner's language.
type UncheckedCLI struct {
	Agent, Version, Checked string
}

// cliCheck is CheckCLIVersions' state: the version of each agent's CLI last
// read and settled, and the wake-up of a launch.
type cliCheck struct {
	once sync.Once
	wake chan struct{}
	seen map[string]string // by agent: the version told about, or checked
}

func (c *cliCheck) init() {
	c.once.Do(func() { c.wake = make(chan struct{}, 1) })
}

func (c *cliCheck) nudge() {
	c.init()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// CheckCLIVersions reads the version of each local adapter's CLI that can
// say which versions this build was checked against, now, at each local
// launch and every CLICheckEvery, until ctx ends. The first time it reads a
// version, and whenever that version changes, a version without captures
// makes the owner get one notice (TellUncheckedCLI). Starts are never
// refused. The notice's key names the agent and the version, so the same
// version is not told again, also after a restart; a notice that could not be
// queued is tried again at the next read. The daemon starts this once.
func (r *Runner) CheckCLIVersions(ctx context.Context) error {
	r.cliCheck.init()
	every := r.CLICheckEvery
	if every <= 0 {
		every = 10 * time.Minute
	}
	for {
		wait := every
		if !r.checkCLIVersions(ctx) {
			wait = min(wait, time.Minute)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-r.cliCheck.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// checkCLIVersions reads each CLI's version once; false when a notice could
// not be queued.
func (r *Runner) checkCLIVersions(ctx context.Context) bool {
	c := &r.cliCheck
	if c.seen == nil {
		c.seen = map[string]string{}
	}
	names := make([]string, 0, len(r.Adapters))
	for name := range r.Adapters {
		names = append(names, name)
	}
	slices.Sort(names)
	ok := true
	for _, name := range names {
		checker, is := r.Adapters[name].(agent.VersionChecker)
		if !is {
			continue
		}
		version, err := checker.CLIVersion(ctx)
		if err != nil || version == "" || c.seen[name] == version {
			if err != nil && ctx.Err() == nil {
				r.Log.Debug("runner: reading the CLI version", "agent", name, "err", err)
			}
			continue
		}
		if !checker.CheckedVersion(version) {
			// Not a warning: it is so soon after each release of the CLI.
			r.Log.Info("this hataori was not checked with this version of the agent's CLI; it is used all the same. If a thread does not start or shows wrong output, update hataori or install the checked version",
				"agent", name, "version", version, "checked", checker.NewestChecked())
			if r.TellUncheckedCLI != nil {
				if err := r.TellUncheckedCLI(ctx, "unchecked-cli:"+name+":"+version, UncheckedCLI{Agent: name, Version: version, Checked: checker.NewestChecked()}); err != nil {
					if ctx.Err() == nil {
						r.Log.Warn("runner: the owner could not be told about an unchecked CLI; trying again", "agent", name, "version", version, "err", err)
					}
					ok = false
					continue
				}
			}
		}
		c.seen[name] = version
	}
	return ok
}

// runningCLIVersion is the version of ad's CLI as it was last read, or "".
func runningCLIVersion(ad agent.Adapter) string {
	if d, ok := ad.(agent.ReportDescriber); ok {
		return agent.CLIVersion(d.ReportIdentity().Version)
	}
	return ""
}
