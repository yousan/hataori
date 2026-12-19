package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/forge"
)

// pullsForge serves the repository owner/name and lists pulls.
type pullsForge struct {
	forge.Forge
	pulls []forge.Pull
}

func (f pullsForge) Serves(string) (forge.Repo, bool) {
	return forge.Repo{Owner: "acme", Name: "app"}, true
}
func (f pullsForge) Pulls(context.Context, forge.Repo, forge.State) (forge.List[forge.Pull], error) {
	return forge.List[forge.Pull]{Items: f.pulls}, nil
}

// The handoff names the open pull request that is the thread's own: one
// whose head is in the repository itself. A pull request from a fork with
// the same branch name, which anyone may open, is not named, nor is one
// whose head repository is not told.
func TestOwnPullIgnoresAForkWithTheSameBranchName(t *testing.T) {
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	fork := forge.Pull{Number: 9, State: "open", Branch: "issue-7", HeadRepo: "stranger/app", URL: "https://github.com/acme/app/pull/9"}
	gone := forge.Pull{Number: 8, State: "open", Branch: "issue-7", URL: "https://github.com/acme/app/pull/8"}
	own := forge.Pull{Number: 5, State: "open", Branch: "issue-7", HeadRepo: "Acme/App", URL: "https://github.com/acme/app/pull/5"}
	for name, c := range map[string]struct {
		pulls []forge.Pull
		want  string
	}{
		"a fork alone":               {[]forge.Pull{fork}, ""},
		"a head repository not told": {[]forge.Pull{gone}, ""},
		"the newest is a fork":       {[]forge.Pull{fork, gone, own}, own.URL},
		"another branch":             {[]forge.Pull{{Number: 6, Branch: "other", HeadRepo: "acme/app"}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			url, state, ok := ownPull(context.Background(), map[string]forge.Forge{"github": pullsForge{pulls: c.pulls}}, "https://github.com/acme/app", "issue-7", lg, control.ThreadID(1))
			if url != c.want || ok != (c.want != "") || (ok && state != "open") {
				t.Fatalf("ownPull = %q, %q, %v; want %q", url, state, ok, c.want)
			}
		})
	}
}
