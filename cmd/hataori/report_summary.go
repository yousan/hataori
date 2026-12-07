package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/reportturn"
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

func requestedReportSummary(ctx context.Context, root string, cfg *instance.Config, db *sql.DB, thread int64, pos uint64, identity func(string) agent.ReportIdentity) (report.Draft, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return report.Draft{}, err
	}
	return report.Summarize(ctx, db, thread, pos, identity, reportIssueURL, func(ctx context.Context, name, scope, prompt string) (string, error) {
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
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return reportturn.Run(ctx, filepath.Join(abs, "state"), host.Command{Path: exe, Args: []string{"report-summary-host"}}, name, ad, model, effort, prompt)
	})
}
