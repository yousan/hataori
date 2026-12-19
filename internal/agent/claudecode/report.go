package claudecode

import "github.com/yousan/hataori/internal/agent"

func (a *Adapter) ReportIdentity() agent.ReportIdentity {
	return agent.ReportIdentity{Name: Name, Version: a.reportVersion.Load()}
}
