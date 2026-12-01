package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/forge/github"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
)

// reportMain is offline and read-only. It does not open instance configuration,
// connect to a daemon, migrate a database, probe a CLI or contact a service.
func reportMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", os.Getenv("HATAORI_ROOT"), "the instance root")
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *root == "" || len(pos) != 1 || !isNumber(pos[0]) {
		fmt.Fprintln(stderr, "usage: hataori report THREAD --root DIR")
		return exitUsage
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(pos[0], "#"), 10, 64)
	path, err := filepath.Abs(filepath.Join(*root, store.File))
	if err != nil {
		fmt.Fprintln(stderr, "hataori report: cannot locate state database")
		return exitError
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		fmt.Fprintln(stderr, "hataori report: cannot open state database")
		return exitError
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	draft, _, err := report.Load(ctx, db, id, reportIdentity, reportIssueURL)
	if errors.Is(err, report.ErrNothing) {
		fmt.Fprintln(stdout, report.ErrNothing)
		return exitError
	}
	if err != nil {
		fmt.Fprintln(stderr, "hataori report: cannot read recorded failure")
		return exitError
	}
	if _, err := fmt.Fprintf(stdout, "%s\n%s\n", draft.Markdown, draft.URL); err != nil {
		return exitError
	}
	return 0
}

func reportIdentity(name string) agent.ReportIdentity {
	factory, ok := agent.Lookup(name)
	if !ok {
		return agent.ReportIdentity{}
	}
	a, err := factory(nil)
	if err != nil {
		return agent.ReportIdentity{}
	}
	if d, ok := a.(agent.ReportDescriber); ok {
		return d.ReportIdentity()
	}
	return agent.ReportIdentity{}
}

func reportIssueURL(title, body string) string {
	return github.NewIssueURL("yousan", "hataori", title, body)
}
