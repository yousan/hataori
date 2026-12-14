package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/reportturn"
	"github.com/yousan/hataori/internal/session"
)

func reportSummaryHostMain(args []string, stderr io.Writer) int {
	if len(args) != 1 {
		return exitUsage
	}
	if err := reportturn.RunHost(args[0]); err != nil {
		fmt.Fprintln(stderr, "report summary host failed")
		return exitError
	}
	return 0
}

func requestedReportSummary(ctx context.Context, root string, cfg *instance.Config, db *sql.DB, thread int64, pos uint64, identity func(string) agent.ReportIdentity, log *slog.Logger) (report.Draft, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return report.Draft{}, err
	}
	return report.Summarize(ctx, db, thread, pos, identity, reportIssueURL, summaryTurn(abs, cfg, log))
}

// summaryLoginLost records on the live machine m that the summary turn for
// the thread was refused because its agent's stored login cannot be used
// (agent.LoginError), so the owner is told as for any expired login. The
// turn runs on a private store, which the login relay does not watch.
func summaryLoginLost(ctx context.Context, m *session.Machine, thread int64, err error, log *slog.Logger) {
	var lost *agent.LoginError
	if m == nil || !errors.As(err, &lost) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if e := m.LoginRefusedFor(ctx, lost.Agent, thread); e != nil {
		log.Error("report summary: recording a login outage", "thread", thread, "err", e)
	}
}

// runSummaryTurn is reportturn.Run; tests replace it to see what a summary
// turn is launched with.
var runSummaryTurn = reportturn.Run

// summaryTurn runs a summary turn of the failed thread's agent in a private
// instance under root's state directory. The model and effort are the ones
// the config gives the agent in the failed thread's scope, replaced by ones
// the adapter's confined launch accepts when it would refuse them: the turn
// is always confined, and the owner did not choose its model. The turn's
// isolated runner logs to log, the caller's (the daemon's) logger.
func summaryTurn(root string, cfg *instance.Config, log *slog.Logger) report.SummaryTurn {
	return func(ctx context.Context, name, scope, prompt string) (string, error) {
		settings, ok := cfg.Adapters[name]
		if !ok {
			return "", errors.New("failed thread's agent is no longer configured")
		}
		factory, ok := agent.Lookup(name)
		if !ok {
			return "", errors.New("configured agent is unavailable")
		}
		ad, err := factory(settings)
		if err != nil {
			return "", err
		}
		defaults := cfg.AgentDefaults[name]
		model, effort := defaults.Model, defaults.Effort
		if name == cfg.Agent {
			model, effort = cmp.Or(model, cfg.Model), cmp.Or(effort, cfg.Effort)
		}
		for _, s := range cfg.Scopes {
			if s.Key == scope && cmp.Or(s.Agent, cfg.Agent) == name {
				model, effort = cmp.Or(s.Model, model), cmp.Or(s.Effort, effort)
				break
			}
		}
		model, effort = agent.ConfinedModel(ad, model, effort)
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return runSummaryTurn(ctx, filepath.Join(root, "state"), host.Command{Path: exe, Args: []string{"report-summary-host"}}, name, ad, model, effort, prompt, log)
	}
}
