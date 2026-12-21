package main

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/instance"
)

func TestConfinedRepositoryLinksUseOnlyConfiguredSourceScope(t *testing.T) {
	entries := []string{
		"https://forge.example/acme/web.git", "git@forge.example:acme/ssh.git",
		"ssh://git@FORGE.EXAMPLE/acme/url.git", "file:///acme/local.git",
		"https://forge.example:443/acme/port.git", "https://forge.example/acme/query.git?",
		"https://forge.example/acme/fragment.git#", "https://forge.example/acme/encoded%2fname.git",
	}
	var repos []instance.Repo
	for _, address := range entries {
		repos = append(repos, instance.Repo{Address: address, Forge: instance.ForgeName(address)})
	}
	cfg := &instance.Config{Scopes: []instance.Scope{
		{Key: "source", Supervisor: &instance.Supervisor{Repos: repos}},
		{Key: "destination", Repo: "https://forge.example/acme/worker"},
		{Key: "other", Supervisor: &instance.Supervisor{Repos: []instance.Repo{{Address: "https://forge.example/acme/other", Forge: "acme/other"}}}},
	}}
	want := map[string][]string{
		"source": {"https://forge.example/acme/web", "https://forge.example/acme/ssh", "https://forge.example/acme/url"},
		"other":  {"https://forge.example/acme/other"},
	}
	if got := confinedRepositoryLinks(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("repository links = %#v, want %#v", got, want)
	}
}
