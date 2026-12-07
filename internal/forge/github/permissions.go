package github

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/yousan/hataori/internal/forge"
)

// permission is the permission endpoint's captured projection. Unknown roles
// and missing capability evidence never grant access to an author's text.
type permission struct {
	Permission string `json:"permission"`
	Role       string `json:"role_name"`
	User       struct {
		Login       string `json:"login"`
		Permissions struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	} `json:"user"`
}

func (p permission) writes(login string) bool {
	if !strings.EqualFold(p.User.Login, login) || !p.User.Permissions.Push {
		return false
	}
	switch p.Role {
	case "admin":
		return p.Permission == "admin"
	case "write", "maintain":
		return p.Permission == "write"
	default:
		return false
	}
}

// Keep the login in one path segment, including GitHub's bot login suffix and
// the "_" of Enterprise Managed User logins (handle_shortcode).
var permissionLogin = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(\[bot\])?$`)

// authorResolver shares results only within one bounded repository read. A later
// read verifies again so revocation and repository changes cannot reuse a grant.
// Failed verification leaves the author unprivileged; explicit scope trust is
// still decided by the supervisor. No permission response or error text escapes.
func (c *client) authorResolver(ctx context.Context, repo forge.Repo) func(*forge.Author) {
	prefix, err := repoPath(repo)
	verified := make(map[string]bool)
	stopped := false
	return func(a *forge.Author) {
		a.Write = false
		if err != nil || ctx.Err() != nil || !permissionLogin.MatchString(a.Login) {
			return
		}
		key := strings.ToLower(a.Login)
		if write, ok := verified[key]; ok {
			a.Write = write
			return
		}
		if stopped {
			return
		}
		var p permission
		_, readErr := c.get(ctx, prefix+"/collaborators/"+a.Login+"/permission", nil, &p)
		var refusal *forge.Error
		// Once this read is denied or rate limited, leave later unknown authors
		// unverified without spending more requests. A new read checks again.
		stopped = errors.As(readErr, &refusal) && (refusal.RateLimited || refusal.Status == 401 || refusal.Status == 403)
		a.Write = readErr == nil && p.writes(a.Login)
		verified[key] = a.Write
	}
}
