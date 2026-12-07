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
