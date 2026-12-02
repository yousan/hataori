package main

import (
	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/runner"
)

// liveReportIdentity reads observations from the configured adapter. A fresh
// offline adapter has no observation and must not probe to fill one in.
func liveReportIdentity(r core.Runner) func(string) agent.ReportIdentity {
	live, ok := r.(*runner.Runner)
	if !ok || live == nil {
		return reportIdentity
	}
	return func(name string) agent.ReportIdentity {
		if describer, ok := live.Adapters[name].(agent.ReportDescriber); ok {
			return describer.ReportIdentity()
		}
		return reportIdentity(name)
	}
}
