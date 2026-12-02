package reviewauthor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func capturedPull(t *testing.T) Pull {
	t.Helper()
	b, err := os.ReadFile("testdata/pull-1251.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := DecodePull(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCapturedBindingHasOnlyPublicProvenance(t *testing.T) {
	p := capturedPull(t)
	s := Source{Repository: "https://github.com/" + p.Base.Repo.FullName, Workspace: "/private/workspace", Agent: "claude-code"}
	c := Checkout{p.Base.Repo.FullName, p.Head.Ref, p.Head.SHA}
	r, err := Bind(s, c, p, p.Base.Repo.FullName, p.Number, p.Head.SHA)
	if err != nil || !r.ClaudeLabel {
		t.Fatalf("receipt=%+v err=%v", r, err)
	}
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "Fingerprint") {
		t.Fatalf("unsafe receipt %s", b)
	}
	s.Agent = "codex"
	r, err = Bind(s, c, p, p.Base.Repo.FullName, p.Number, p.Head.SHA)
	if err != nil || r.ClaudeLabel {
		t.Fatalf("wrong default author route: %+v %v", r, err)
	}
}

func TestBindingRejectsStaleForeignOrAmbiguousIdentity(t *testing.T) {
	for name, change := range map[string]func(*Source, *Checkout, *Pull){
		"stored-repo":             func(s *Source, c *Checkout, p *Pull) { s.Repository = "https://github.com/other/project" },
		"checkout-repo":           func(s *Source, c *Checkout, p *Pull) { c.Repository = "other/project" },
		"fork":                    func(s *Source, c *Checkout, p *Pull) { p.Head.Repo.FullName = "other/project" },
		"target-repo":             func(s *Source, c *Checkout, p *Pull) { p.Base.Repo.FullName = "other/project" },
		"stale-local-head":        func(s *Source, c *Checkout, p *Pull) { c.Head = strings.Repeat("a", 40) },
		"stale-remote-head":       func(s *Source, c *Checkout, p *Pull) { p.Head.SHA = strings.Repeat("a", 40) },
		"wrong-branch":            func(s *Source, c *Checkout, p *Pull) { c.Branch = "other-branch" },
		"detached":                func(s *Source, c *Checkout, p *Pull) { c.Branch = "" },
		"target-branch":           func(s *Source, c *Checkout, p *Pull) { p.Base.Ref = p.Head.Ref },
		"wrong-pr":                func(s *Source, c *Checkout, p *Pull) { p.Number++ },
		"closed":                  func(s *Source, c *Checkout, p *Pull) { p.State = "closed" },
		"unknown-provider":        func(s *Source, c *Checkout, p *Pull) { s.Agent = "unknown" },
		"private-head":            func(s *Source, c *Checkout, p *Pull) { *p.Head.Repo.Private = true },
		"private-base":            func(s *Source, c *Checkout, p *Pull) { *p.Base.Repo.Private = true },
		"unknown-head-visibility": func(s *Source, c *Checkout, p *Pull) { p.Head.Repo.Private = nil },
		"unknown-base-visibility": func(s *Source, c *Checkout, p *Pull) { p.Base.Repo.Private = nil },
	} {
		t.Run(name, func(t *testing.T) {
			p := capturedPull(t)
			repo, number, head := p.Base.Repo.FullName, p.Number, p.Head.SHA
			s := Source{Repository: "https://github.com/" + repo, Agent: "claude-code"}
			c := Checkout{repo, p.Head.Ref, head}
			change(&s, &c, &p)
			if _, err := Bind(s, c, p, repo, number, head); err != ErrBinding {
				t.Fatalf("accepted mismatched identity: %v", err)
			}
		})
	}
}

func TestRepositoryDoesNotInterpretCredentialsOrEndpoints(t *testing.T) {
	for _, address := range []string{"https://github.com/example/project.git", "ssh://git@github.com/example/project.git", "git@github.com:example/project.git"} {
		if r, err := Repository(address); err != nil || r != "example/project" {
			t.Fatalf("%s: %s %v", address, r, err)
		}
	}
	for _, address := range []string{"https://token@github.com/example/project", "https://github.com.evil/example/project", "https://github.com:443/example/project", "https://github.com/example/project?redirect=x", "file:///private/repo", "ext::command", "https://github.com/example/project/../../other", "https://github.com/example/%70roject"} {
		if _, err := Repository(address); err != ErrBinding {
			t.Fatalf("accepted unsafe repository address %q", address)
		}
	}
}

func TestDecodeRefusesUnknownDraftAndLabelState(t *testing.T) {
	b, err := os.ReadFile("testdata/pull-1251.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"draft", "labels"} {
		var payload map[string]any
		if err := json.Unmarshal(b, &payload); err != nil {
			t.Fatal(err)
		}
		for _, absent := range []bool{false, true} {
			payload[field] = nil
			if absent {
				delete(payload, field)
			}
			changed, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodePull(changed); err != ErrBinding {
				t.Fatal("accepted unknown draft/label state")
			}
		}
	}
}

func TestDecodeCapturedNonemptyLabels(t *testing.T) {
	b, err := os.ReadFile("testdata/pull-cli-15207.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := DecodePull(b)
	if err != nil || len(p.Labels) != 2 || p.Labels[0].Name != "external" || p.Labels[1].Name != "ready-for-review" || p.HasClaudeLabel() {
		t.Fatal("could not decode captured label-bearing API response")
	}
}

func TestNoncanonicalAuthorLabelCannotBecomeEitherVerifiedRoute(t *testing.T) {
	for _, agent := range []string{"codex", "claude-code"} {
		p := capturedPull(t)
		p.Labels = append(p.Labels, struct {
			Name string `json:"name"`
		}{"Agent:Claude-Code"})
		s := Source{Repository: "https://github.com/" + p.Base.Repo.FullName, Agent: agent}
		c := Checkout{p.Base.Repo.FullName, p.Head.Ref, p.Head.SHA}
		if _, err := Bind(s, c, p, p.Base.Repo.FullName, p.Number, p.Head.SHA); err != ErrBinding {
			t.Fatal("accepted a noncanonical label as verified author routing")
		}
	}
}
