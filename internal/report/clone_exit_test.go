package report

import (
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestCloneExitCapture(t *testing.T) {
	b, err := os.ReadFile("testdata/clone-exit.txt")
	if err != nil {
		t.Fatal(err)
	}
	reason := strings.TrimSuffix(string(b), "\n")
	want := "start: workspace: git clone <url> failed: signal: terminated"
	if got := Scrub(reason); got != want {
		t.Fatalf("lost the diagnostic or kept the repository: %q", got)
	}
	d := Build(Failure{Operation: "start", Reason: reason}, agent.ReportIdentity{Name: "test-agent"}, testIssueURL)
	if d.Reason != want || !strings.Contains(d.Markdown, "\n"+want+"\n") || strings.Contains(d.Markdown, "example.com") {
		t.Fatalf("draft: %+v", d)
	}
}

// The signal and exit variants are generated invariants, not extra real captures.
func TestCloneExitVariants(t *testing.T) {
	const repo = "https://user:token@private.example/owner/repo.git"
	for _, tail := range []string{
		"signal: terminated", "signal: killed", "signal: interrupt", "signal: hangup", "signal: quit",
		"signal: aborted", "signal: segmentation fault", "signal: broken pipe", "signal: bus error",
		"signal: alarm clock", "signal: illegal instruction", "signal: floating point exception",
		"exit status 1", "exit status 128", "exit status 255", "exit status 0",
	} {
		want := "start: workspace: git clone <url> failed: " + tail
		for _, r := range []string{
			repo, "ssh://git@private.example:22/repo", "file:///private/repo", "www.private.example/repo",
			// git's user@host:path form, which the workspace maker accepts (#1830).
			"git@private.example:owner/repo.git", "deploy.bot@private-host:repo", "git@private.example:/srv/repo.git",
			// Paths the sensitive pass splits into several markers.
			"git@private.example:owner/www.private.example.git", "git@private.example:team@corp/repo",
		} {
			got := Scrub("start: workspace: git clone " + r + " failed: " + tail)
			if got != want {
				t.Errorf("%s %s: %q", r, tail, got)
			}
			assertScrubbed(t, got)
		}
	}
	// The workspace maker masks credentials with *** before the report sees them.
	if got := Scrub("start: workspace: git clone https://***@private.example/r.git failed: exit status 128"); got != "start: workspace: git clone <url> failed: exit status 128" {
		t.Errorf("masked userinfo: %q", got)
	}
}

// Every real refusal of a repository says in words what to correct, and
// nothing of what git or the remote wrote (#3058).
func TestCloneRefusalCaptures(t *testing.T) {
	b, err := os.ReadFile("testdata/clone-refusals.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	want := []string{
		"it needs authentication, and git has no credentials for it on this machine",
		"it refused the credentials git has for it on this machine",
		"repository not found",
		"it does not exist, or git has no access to it from this machine",
		"ssh is not installed on this machine",
	}
	if len(lines) != len(want) {
		t.Fatalf("%d captures, want %d", len(lines), len(want))
	}
	for i, line := range lines {
		if got := Scrub(line); got != cloneURLHead+want[i] {
			t.Errorf("%q\n got %q\nwant %q", line, got, cloneURLHead+want[i])
		}
		// The same end after a user@host:path address, and after a server's words.
		_, tail, _ := strings.Cut(line, " failed: ")
		if got := Scrub("start: workspace: git clone git@private.example:owner/repo.git failed: " + tail); got != cloneURLHead+want[i] {
			t.Errorf("scp address: %q", got)
		}
	}
	const said = "start: workspace: git clone https://private.example/r failed: remote: hunter2; remote: see https://private.example/x; fatal: Authentication failed for 'https://private.example/r/'"
	if got := Scrub(said); got != cloneURLHead+want[1] {
		t.Errorf("with remote lines: %q", got)
	}
}

func TestCloneExitRejectsOtherTails(t *testing.T) {
	const head = "start: workspace: git clone https://private.example/owner/repo.git failed: "
	for _, in := range []string{
		// What git writes to stderr is never kept, even if it looks harmless;
		// only the whole forms of cloneRefusals are named.
		head + "fatal: repository 'https://private.example/owner/repo.git/' not found; hunter2",
		head + "hunter2; fatal: repository 'https://private.example/owner/repo.git/' not found",
		head + "fatal: repository 'secret words' not found",
		head + "fatal: could not read Username for 'https://private.example': No such device or address",
		head + "remote: a; remote: b; remote: c; fatal: Authentication failed for 'https://private.example/'",
		head + "error: cannot run ssh: No such file or directory",
		"resume: workspace: git clone https://private.example/r failed: fatal: repository 'https://private.example/r/' not found",
		head + "Cloning into '/srv/workspaces/12/tmp'...",
		head + "remote: Invalid username or password.",
		head + "remote: password is hunter2",
		head + "error: RPC failed; HTTP 500 curl 22",
		head + "exit status 128\nfatal: secret remote message",
		head + "fatal: something\nsignal: terminated",
		head + "signal: terminated\nfatal: secret remote message",
		head + "signal: terminated (core dumped)",
		head + "signal: terminated extra",
		head + "signal: terminated.",
		head + "signal: Terminated",
		head + "signal: trace/breakpoint trap",
		head + "signal: user defined signal 1",
		head + "signal: unknown signal 99",
		head + "signal: ",
		head + "signal:",
		head + "signal: pwned",
		head + "signal: terminated; exit status 1",
		head + "exit status",
		head + "exit status 1000",
		head + "exit status -1",
		head + "exit status 1 extra",
		head + "exit status one",
		head + "exit status 1.5",
		head + "exit status 12345678901234567890",
		head + "exit code 1",
		head + "exit status 1 password=hunter2",
		head + "",
		// Other prefixes, repository shapes and operations.
		"resume: workspace: git clone https://private.example/r failed: exit status 1",
		"workspace: git clone https://private.example/r failed: exit status 1",
		"turn: workspace: git clone https://private.example/r failed: exit status 1",
		"private-prefix " + head + "exit status 1",
		"user wrote: " + head + "exit status 1",
		`"` + head + `exit status 1"`,
		head + "exit status 1 " + head + "exit status 1",
		"start: workspace: git clone https://private.example/a b failed: exit status 1",
		"start: workspace: git clone failed: exit status 1",
		"start: workspace: git clone /srv/private/repo failed: exit status 1",
		"start: workspace: git clone relative/private failed: exit status 1",
		"start: workspace: git clone secret-repo failed: exit status 1",
		"start: workspace: git clone <email> failed: exit status 1",
		// Only a whole user@host:path address is a repository: not an e-mail
		// address, an address without a user or path, or text around one.
		"start: workspace: git clone alice@private.example failed: exit status 1",
		"start: workspace: git clone alice@private.example: failed: exit status 1",
		"start: workspace: git clone @private.example:repo failed: exit status 1",
		"start: workspace: git clone private.example:repo failed: exit status 1",
		"start: workspace: git clone git@private.example:repo password failed: exit status 1",
		"start: workspace: git clone git@private.example:repo\tpassword failed: exit status 1",
		"start: workspace: git clone git@private.example:repo\nfailed: exit status 1",
		"start: workspace: git clone git@private.example:repo failed:  exit status 1",
		"start: workspace: git clone git@private.example:repo failed: exit status 1000",
		"start: workspace: git clone git@private.example:repo failed: exit status 1 extra",
		"start: workspace: git clone git@private_host:repo failed: exit status 1",
		"start: workspace: git clone git@private.example:repo failed: fatal: secret remote message",
		"start: workspace: git clone git@private.example:repo failed: exit status 1\nfatal: secret",
		"resume: workspace: git clone git@private.example:repo failed: exit status 1",
		"user wrote: start: workspace: git clone git@private.example:repo failed: exit status 1",
		"start: workspace: git clone <host> failed: exit status 1",
		"start: workspace: git clone https://private.example/r\nfailed: exit status 1",
		"start: workspace: git clone https://private.example/r failed: exit status 1\nstart: workspace: git clone https://private.example/r failed: exit status 1",
		"start: workspace: git clone https://private.example/r failed:  exit status 1",
		"start: workspace: git clone https://private.example/r failed: Exit status 1",
		"start: workspace: Git clone https://private.example/r failed: exit status 1",
	} {
		got := Scrub(in)
		if !strings.HasPrefix(got, "<redacted>") {
			t.Errorf("%q became readable: %q", in, got)
		}
		assertScrubbed(t, got)
	}
}
