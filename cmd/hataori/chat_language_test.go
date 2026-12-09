package main

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/surface"
)

func TestConfiguredChatLanguageReachesFrontEnds(t *testing.T) {
	// Construction needs no driver operations, account, credential or network.
	for _, name := range []string{"language-first", "language-second"} {
		if err := surface.Register(name, func(*os.Root, []byte) (surface.Driver, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
	}
	confDir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer confDir.Close()
	const config = `{"owner":"ada","trigger":"!go","idle":"30m","language":"ja",
	  "people":[{"name":"ada","ids":["language-first:a","language-second:a"],"language":"en"},
	            {"name":"bea","ids":["language-first:b"]}],
	  "drivers":{"language-first":{},"language-second":{}}}`
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	for _, input := range []string{config, strings.Replace(config, `"language":"ja",`, "", 1)} {
		cfg, err := instance.ParseConfig([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		c := &core.Core{Owners: map[string]control.ScopeOwner{}}
		fronts, err := frontEnds(t.TempDir(), confDir, cfg, nil, c, &relay.Relay{}, logger)
		if err != nil || len(fronts) != 2 {
			t.Fatalf("front ends = %d, %v", len(fronts), err)
		}
		for _, front := range fronts {
			for _, name := range []string{"bea", "ada", "", "bea"} {
				want := cfg.Language
				if name == "ada" {
					want = "en"
				}
				got, err := front.MessageLanguage(name)
				if err != nil || got != want {
					t.Fatalf("%s/%q = %q, %v; want %q", front.Name, name, got, err, want)
				}
			}
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("construction logged content: %q", logs.String())
	}
}

// A scope's language reaches every front end, not only its own client's:
// show_in lets another client's link show the scope's threads, and their
// shared messages are in the scope's language there too (#2017). A scope
// with no language follows the instance's.
func TestScopeLanguageReachesOtherClientsFrontEnds(t *testing.T) {
	for _, name := range []string{"scope-language-a", "scope-language-b"} {
		if err := surface.Register(name, func(*os.Root, []byte) (surface.Driver, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
	}
	confDir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer confDir.Close()
	const config = `{"owner":"ada","trigger":"!go","idle":"30m",
	  "people":[{"name":"ada","ids":["scope-language-a:a","scope-language-b:a"]}],
	  "drivers":{"scope-language-a":{},"scope-language-b":{}},
	  "scopes":[{"key":"S","client":"scope-language-a","enabled":true,"language":"ja","show_in":["scope-language-b:D"]},
	            {"key":"D","client":"scope-language-b","enabled":true}]}`
	for _, c := range []struct {
		config      string
		s, d, other string // the languages of S, D and a scope not configured
	}{
		{config, "ja", "en", "en"},
		{strings.Replace(config, `"idle":"30m",`, `"idle":"30m","language":"ja",`, 1), "ja", "ja", "ja"},
		{strings.Replace(config, `"language":"ja",`, "", 1), "en", "en", "en"},
	} {
		cfg, err := instance.ParseConfig([]byte(c.config))
		if err != nil {
			t.Fatal(err)
		}
		c0 := &core.Core{Owners: map[string]control.ScopeOwner{}}
		fronts, err := frontEnds(t.TempDir(), confDir, cfg, nil, c0, &relay.Relay{}, slog.New(slog.DiscardHandler))
		if err != nil || len(fronts) != 2 {
			t.Fatalf("front ends = %d, %v", len(fronts), err)
		}
		for _, front := range fronts {
			for scope, want := range map[string]string{"S": c.s, "D": c.d, "elsewhere": c.other} {
				if got, err := front.ScopeLanguage(scope); err != nil || got != want {
					t.Errorf("front end %s: ScopeLanguage(%q) = %q, %v; want %q", front.Name, scope, got, err, want)
				}
			}
		}
	}
}
