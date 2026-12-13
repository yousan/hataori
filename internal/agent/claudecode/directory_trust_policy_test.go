package claudecode

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// These are normalized policy inputs, not terminal captures. Screen recognition
// remains covered by the existing capture tests and does not call this policy.
func TestDirectoryTrustPolicyDecisionTable(t *testing.T) {
	for _, directory := range []string{".claude/skills", ".claude/agents", ".claude/commands"} {
		for _, settings := range [][]string{
			nil,
			{".claude/settings.json"},
			{".claude/settings.local.json"},
			{".claude/settings.json", ".claude/settings.local.json"},
		} {
			declarations := append([]string{directory}, settings...)
			checkDirectoryTrustCombinations(t, declarations)
		}
	}
	checkDirectoryTrustCombinations(t, []string{
		".claude/skills", ".claude/agents", ".claude/commands",
		".claude/settings.json", ".claude/settings.local.json",
	})
}

func checkDirectoryTrustCombinations(t *testing.T, declarations []string) {
	t.Helper()
	// Each subset of missing trust entries must be reported, in declaration order.
	for missing := 0; missing < 1<<len(declarations); missing++ {
		t.Run(fmt.Sprintf("%s/missing=%d", strings.Join(declarations, "+"), missing), func(t *testing.T) {
			trust := []string{"unrelated-entry"}
			var want []string
			for i, declaration := range declarations {
				if missing&(1<<i) != 0 {
					want = append(want, declaration)
				} else {
					trust = append(trust, declaration)
				}
			}
			for _, complete := range []bool{false, true} {
				for _, home := range []bool{false, true} {
					input := directoryTrustInput{Declarations: declarations, Complete: complete, HomeDialog: home}
					eligible, untrusted := directoryTrustPolicy(input, trust)
					if eligible != (missing == 0 && complete && !home) || !slices.Equal(untrusted, want) {
						t.Fatalf("complete=%v home=%v: eligible=%v untrusted=%q; want eligible=%v untrusted=%q",
							complete, home, eligible, untrusted, missing == 0 && complete && !home, want)
					}
				}
			}
		})
	}
}

func TestDirectoryTrustPolicyExactEntries(t *testing.T) {
	for _, declaration := range []string{
		".claude/skills", ".claude/agents", ".claude/commands",
		".claude/settings.json", ".claude/settings.local.json",
	} {
		for _, other := range []string{
			".claude", declaration + "/child", strings.ToUpper(declaration),
			declaration + "-other", declaration + "/", "./" + declaration,
			" " + declaration, declaration + " ",
		} {
			t.Run(declaration+"/"+other, func(t *testing.T) {
				// Neither a near-match trust entry nor a near-match declaration grants trust.
				for _, pair := range [][2]string{{declaration, other}, {other, declaration}, {other, other}} {
					input := directoryTrustInput{Declarations: []string{pair[0]}, Complete: true}
					eligible, untrusted := directoryTrustPolicy(input, []string{pair[1]})
					if eligible || !slices.Equal(untrusted, input.Declarations) {
						t.Fatalf("declaration=%q trust=%q: eligible=%v untrusted=%q", pair[0], pair[1], eligible, untrusted)
					}
				}
			})
		}
	}
}

func TestDirectoryTrustPolicyUnknownAndEmpty(t *testing.T) {
	for _, declarations := range [][]string{
		nil, {}, {""}, {".claude/plugins"}, {".mcp.json"},
		{".claude/skills", "unknown"}, {".claude/agents", ""},
	} {
		t.Run(fmt.Sprintf("%q", declarations), func(t *testing.T) {
			eligible, untrusted := directoryTrustPolicy(directoryTrustInput{Declarations: declarations, Complete: true}, declarations)
			if eligible {
				t.Fatal("unknown or empty declarations became eligible even though all entries were trusted")
			}
			var want []string
			if len(declarations) > 0 {
				want = declarations[len(declarations)-1:]
			}
			if !slices.Equal(untrusted, want) {
				t.Fatalf("untrusted=%q; want %q", untrusted, want)
			}
		})
	}
}

func TestDirectoryTrustPolicyLaunchOptionsDoNotSupplyTrust(t *testing.T) {
	for _, spec := range []agent.Spec{
		{}, {NoProjectSettings: true}, {Confine: &agent.Confinement{}},
		{NoProjectSettings: true, Confine: &agent.Confinement{}},
	} {
		input := directoryTrustInput{Declarations: []string{".claude/skills", ".claude/settings.json"}, Complete: true}
		eligible, untrusted := directoryTrustPolicy(input, spec.TrustFiles)
		if eligible || !slices.Equal(untrusted, input.Declarations) {
			t.Fatalf("launch options supplied trust: eligible=%v untrusted=%q", eligible, untrusted)
		}
	}
}
