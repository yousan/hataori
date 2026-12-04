package report

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/version"
)

const MaxURL = 8000

// Failure contains only facts selected from the failing state event. It has
// no conversation, title, repository, workspace or chat identity fields.
type Failure struct {
	Operation string
	From      string
	Reason    string
	At        time.Time
}

// Draft is safe to show separately from any private thread context.
type Draft struct {
	Title        string
	Markdown     string
	URL          string
	Reason       string
	Version      string
	Adapter      string
	OS           string
	Architecture string
	CLIVersion   string
	Operation    string
	State        string
	Date         string
	Summary      string
}

var adapterName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var cliVersion = regexp.MustCompile(`^v?[0-9]{1,3}(?:\.[0-9]{1,3}){1,3}$`)
var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func buildVersion() string {
	v := version.Version
	if v != "dev" && !cliVersion.MatchString(v) {
		v = "unknown"
	}
	b := version.ReadBuild()
	s := "hataori " + v
	if commitID.MatchString(b.Commit) {
		s += " (commit " + b.Commit
		if b.Modified {
			s += ", modified"
		}
		return s + ")"
	}
	return s + " (no commit in its build info)"
}

func oneOf(s string, allowed ...string) string {
	for _, a := range allowed {
		if s == a {
			return a
		}
	}
	return "unknown"
}

// Build uses trusted adapter identity and closed vocabularies for all other
// metadata. Even malformed recorded state cannot add fields or Markdown.
func Build(f Failure, a agent.ReportIdentity, issueURL func(title, body string) string) Draft {
	name := a.Name
	if !adapterName.MatchString(name) {
		name = "unknown"
	}
	v := a.Version
	if !cliVersion.MatchString(v) {
		v = "unknown"
	}
	op := oneOf(f.Operation, "start", "resume", "turn", "input")
	from := oneOf(f.From, "creating", "idle", "running", "waiting", "asleep", "failed", "closed", "removed")
	d := Draft{Title: "Thread failure during " + op, Reason: scrubSettingsRefusal(f.Reason, a.Name), Version: buildVersion(), Adapter: name, OS: runtime.GOOS, Architecture: runtime.GOARCH, CLIVersion: v, Operation: op, State: from + " → failed", Date: f.At.UTC().Format("2006-01-02")}
	body := func(reason string) string {
		return fmt.Sprintf("- Hataori: %s\n- OS: %s\n- Architecture: %s\n- Agent adapter: %s\n- CLI version: %s\n- Operation: %s\n- State: %s → failed\n- Date (UTC): %s\n- Failure reason:\n\n```text\n%s\n```\n",
			d.Version, runtime.GOOS, runtime.GOARCH, name, v, op, from, f.At.UTC().Format("2006-01-02"), reason)
	}
	link := func(b string) string {
		if issueURL == nil {
			return ""
		}
		return issueURL(d.Title, b)
	}
	d.Markdown = body(d.Reason)
	d.URL = link(d.Markdown)
	// Bound the encoded bytes, not the unescaped characters. Preserve all
	// metadata and shorten only the reason, explicitly marking the cut.
	if len(d.URL) > MaxURL {
		r := []rune(strings.TrimSuffix(d.Reason, truncated))
		for len(d.URL) > MaxURL && len(r) > 0 {
			r = r[:len(r)-1]
			d.Markdown = body(string(r) + truncated)
			d.URL = link(d.Markdown)
		}
	}
	return d
}
