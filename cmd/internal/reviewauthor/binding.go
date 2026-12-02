package reviewauthor

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/yousan/hataori/internal/forge"
)

const ClaudeLabel = "agent:claude-code"

var ErrBinding = errors.New("author provenance does not match the exact open PR head; retain existing review coverage")
var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Pull holds only public binding fields; bodies, author accounts and model text
// are deliberately absent. The original API bytes are never printed.
type Pull struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Head   struct {
		SHA  string `json:"sha"`
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
			Private  *bool  `json:"private"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
			Private  *bool  `json:"private"`
		} `json:"repo"`
	} `json:"base"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func DecodePull(b []byte) (Pull, error) {
	var p Pull
	if len(b) > 4<<20 || json.Unmarshal(b, &p) != nil {
		return Pull{}, ErrBinding
	}
	var required struct {
		Draft  *bool           `json:"draft"`
		Labels json.RawMessage `json:"labels"`
	}
	if json.Unmarshal(b, &required) != nil || required.Draft == nil || len(required.Labels) == 0 || string(required.Labels) == "null" {
		return Pull{}, ErrBinding
	}
	return p, nil
}

// Checkout is read from the workspace recorded by the instance, never a path
// supplied in a PR. It identifies the currently checked out branch and commit.
type Checkout struct{ Repository, Branch, Head string }

// Receipt is the public projection of a successful exact-head observation.
// It is not a signature, review, commit-authorship proof or merge permission.
// A caller must obtain it directly from its trusted invocation, not PR text.
type Receipt struct {
	Version     int    `json:"version"`
	Source      string `json:"source"`
	Repository  string `json:"repository"`
	Pull        int    `json:"pull"`
	Head        string `json:"head"`
	Branch      string `json:"branch"`
	Draft       bool   `json:"draft"`
	Agent       string `json:"agent"`
	ClaudeLabel bool   `json:"claude_label"`
}

// Bind checks metadata, checkout and remote PR identity before any write.
func Bind(s Source, c Checkout, p Pull, repository string, number int, head string) (Receipt, error) {
	r, err := forge.ParseRepo(repository)
	if err != nil || r.String() != repository || number <= 0 || !fullSHA.MatchString(head) {
		return Receipt{}, ErrBinding
	}
	for _, label := range p.Labels {
		if strings.EqualFold(label.Name, ClaudeLabel) && label.Name != ClaudeLabel {
			return Receipt{}, ErrBinding
		}
	}
	stored, err := Repository(s.Repository)
	if err != nil || !strings.EqualFold(stored, repository) || !strings.EqualFold(c.Repository, repository) ||
		p.Head.Repo.Private == nil || *p.Head.Repo.Private || p.Base.Repo.Private == nil || *p.Base.Repo.Private ||
		p.Number != number || p.State != "open" || !strings.EqualFold(p.Head.Repo.FullName, repository) ||
		!strings.EqualFold(p.Base.Repo.FullName, repository) || p.Head.SHA != head || c.Head != head ||
		c.Branch == "" || c.Branch != p.Head.Ref || p.Base.Ref == "" || p.Base.Ref == c.Branch ||
		(s.Agent != "codex" && s.Agent != "claude-code") {
		return Receipt{}, ErrBinding
	}
	return Receipt{Version: 1, Source: "hataori recorded thread/session metadata", Repository: repository,
		Pull: number, Head: head, Branch: c.Branch, Draft: p.Draft, Agent: s.Agent, ClaudeLabel: s.Agent == "claude-code"}, nil
}

func (p Pull) HasClaudeLabel() bool {
	for _, l := range p.Labels {
		if l.Name == ClaudeLabel {
			return true
		}
	}
	return false
}

// Repository accepts only credential-free GitHub clone addresses. It does not
// contact the address, consult local configuration or follow redirects.
func Repository(address string) (string, error) {
	var path string
	if strings.HasPrefix(address, "git@github.com:") {
		path = strings.TrimPrefix(address, "git@github.com:")
	} else {
		u, err := url.Parse(address)
		if err != nil || u.Host != "github.com" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
			return "", ErrBinding
		}
		if u.Scheme == "https" && u.User == nil || u.Scheme == "ssh" && u.User != nil && u.User.String() == "git" {
			path = strings.TrimPrefix(u.Path, "/")
		} else {
			return "", ErrBinding
		}
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	r, err := forge.ParseRepo(path)
	if err != nil {
		return "", ErrBinding
	}
	return r.String(), nil
}
