package main

import (
	"net/url"
	"strings"

	"github.com/yousan/hataori/internal/instance"
)

// confinedRepositoryLinks derives web roots only from the trusted scope's
// repository configuration. It never learns an allowlist from a posted link,
// a worker's repository or a destination channel's scope.
func confinedRepositoryLinks(cfg *instance.Config) map[string][]string {
	out := make(map[string][]string)
	for _, scope := range cfg.Scopes {
		if scope.Supervisor == nil {
			continue
		}
		for _, repo := range scope.Supervisor.Repos {
			name := instance.ForgeName(repo.Address)
			if name == "" || name != repo.Forge {
				continue
			}
			var host string
			if strings.Contains(repo.Address, "://") {
				u, err := url.Parse(repo.Address)
				if err != nil || u.Port() != "" || u.ForceQuery || strings.ContainsAny(repo.Address, "?#%\\") {
					continue
				}
				host = u.Hostname()
			} else {
				host, _, _ = strings.Cut(repo.Address, ":")
				if _, after, ok := strings.Cut(host, "@"); ok {
					host = after
				}
			}
			out[scope.Key] = append(out[scope.Key], "https://"+strings.ToLower(host)+"/"+name)
		}
	}
	return out
}
