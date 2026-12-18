package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// limitDescription returns a description of n runes. Japanese runes are three
// bytes each, so a limit that counted bytes would refuse 34 of them.
func limitDescription(t *testing.T, n int, japanese bool) string {
	t.Helper()
	r := "d"
	if japanese {
		r = "説"
	}
	s := strings.Repeat(r, n)
	if got := utf8.RuneCountInString(s); got != n {
		t.Fatalf("%d runes, want %d", got, n)
	}
	return s
}

func limitArgs(n int) []surface.ArgSpec {
	out := make([]surface.ArgSpec, n)
	for i := range out {
		out[i] = surface.ArgSpec{Name: fmt.Sprintf("a%d", i), Description: "d"}
	}
	return out
}

func limitCommands(n int) []surface.CommandSpec {
	out := make([]surface.CommandSpec, n)
	for i := range out {
		out[i] = surface.CommandSpec{Name: fmt.Sprintf("c%d", i), Description: "d"}
	}
	return out
}

// Over Discord's limits, registration is refused before the service is
// called, and the error names the limit that was exceeded.
func TestCommandLimitsRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		specs func(t *testing.T) []surface.CommandSpec
		want  string
	}{
		{"command description of 101 runes", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: limitDescription(t, 101, false)}}
		}, `command "new": the description must have 1 to 100 characters`},
		{"command description of 101 Japanese runes", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: limitDescription(t, 101, true)}}
		}, `command "new": the description must have 1 to 100 characters`},
		{"empty argument description", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: "d", Args: []surface.ArgSpec{{Name: "a", Description: ""}}}}
		}, `argument "a": the description must have 1 to 100 characters`},
		{"argument description of 101 runes", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: "d", Args: []surface.ArgSpec{{Name: "a", Description: limitDescription(t, 101, false)}}}}
		}, `argument "a": the description must have 1 to 100 characters`},
		{"argument description of 101 Japanese runes", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: "d", Args: []surface.ArgSpec{{Name: "a", Description: limitDescription(t, 101, true)}}}}
		}, `argument "a": the description must have 1 to 100 characters`},
		{"26 arguments", func(t *testing.T) []surface.CommandSpec {
			return []surface.CommandSpec{{Name: "new", Description: "d", Args: limitArgs(26)}}
		}, `command "new" has 26 arguments, at most 25 fit`},
		{"101 commands", func(t *testing.T) []surface.CommandSpec {
			return limitCommands(101)
		}, "101 commands, at most 100 can be registered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeREST(t)
			specs := tc.specs(t)
			err := testDriver(t, botID(t), r, nil).register(context.Background(), specs)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("refused with %q, want %q", err, tc.want)
			}
			if n := r.called(""); n != 0 {
				t.Fatalf("the service was called %d times", n)
			}
		})
	}
}

// At Discord's limits, the commands are registered as given: 100 Japanese
// runes in a command's and an argument's description, 25 arguments and 100
// commands.
func TestCommandLimitsAccepted(t *testing.T) {
	ja := limitDescription(t, 100, true) // Discord's limit, not maxCommandDescription
	for _, tc := range []struct {
		name  string
		specs []surface.CommandSpec
	}{
		{"command description of 100 Japanese runes", []surface.CommandSpec{{Name: "new", Description: ja}}},
		{"argument description of 100 Japanese runes", []surface.CommandSpec{{Name: "new", Description: "d", Args: []surface.ArgSpec{{Name: "a", Description: ja}}}}},
		{"25 arguments", []surface.CommandSpec{{Name: "new", Description: "d", Args: limitArgs(25)}}},
		{"100 commands", limitCommands(100)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeREST(t)
			r.serve(t, "GET /applications/@me", "commands/rest-application.json")
			r.serveJSON(t, "GET "+commandsKey(t), 200, []any{})
			r.serve(t, "PUT "+commandsKey(t), "commands/rest-commands-set.json")
			if err := testDriver(t, botID(t), r, nil).register(context.Background(), tc.specs); err != nil {
				t.Fatal(err)
			}
			puts := r.requests("PUT " + commandsKey(t))
			if len(puts) != 1 {
				t.Fatalf("%d registrations, want 1", len(puts))
			}
			var got []wireCommand
			if err := json.Unmarshal(puts[0].body, &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.specs) {
				t.Fatalf("registered %d commands, want %d", len(got), len(tc.specs))
			}
			for i, s := range tc.specs {
				g := got[i]
				if g.Name != s.Name || g.Description != s.Description || len(g.Options) != len(s.Args) {
					t.Fatalf("registered %q %q with %d arguments, want %q %q with %d", g.Name, g.Description, len(g.Options), s.Name, s.Description, len(s.Args))
				}
				for j, a := range s.Args {
					if g.Options[j].Name != a.Name || g.Options[j].Description != a.Description {
						t.Fatalf("registered argument %q %q, want %q %q", g.Options[j].Name, g.Options[j].Description, a.Name, a.Description)
					}
				}
			}
		})
	}
}
