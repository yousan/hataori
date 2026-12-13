package chat

import (
	"strings"
	"testing"
)

func TestAgentSwitchText(t *testing.T) {
	type want struct{ en, ja string }
	for _, line := range []struct {
		name   string
		kind   agentSwitchLine
		reason string
		want   func(agent string) want
	}{
		{"switched", agentSwitchSwitched, "", func(a string) want {
			return want{
				"This thread switched to " + a + ".",
				"このスレッドは " + a + " に切り替わりました。",
			}
		}},
		{"moved", agentSwitchMoved, "", func(a string) want {
			return want{
				"This thread moved to " + a + " because its agent's usage window is used up.",
				"エージェントの利用枠を使い切ったため、このスレッドは " + a + " に移りました。",
			}
		}},
		{"moved-ignores-reason", agentSwitchMoved, agentSwitchNotAllowed, func(a string) want {
			return want{
				"This thread moved to " + a + " because its agent's usage window is used up.",
				"エージェントの利用枠を使い切ったため、このスレッドは " + a + " に移りました。",
			}
		}},
		{"pending", agentSwitchPending, "", func(a string) want {
			return want{
				"This thread will switch to " + a + " when the current turn ends.",
				"現在のターンが終わったら、このスレッドは " + a + " に切り替わります。",
			}
		}},
		{"not-configured", agentSwitchNotApplied, agentSwitchNotConfigured, func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the agent is no longer configured.",
				a + " への切り替えは行われませんでした: そのエージェントは設定から外れています。",
			}
		}},
		{"unavailable", agentSwitchNotApplied, agentSwitchUnavailable, func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the agent is not available on this thread's machine.",
				a + " への切り替えは行われませんでした: このスレッドのマシンではそのエージェントを使えません。",
			}
		}},
		{"not-allowed", agentSwitchNotApplied, agentSwitchNotAllowed, func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the switch is not allowed.",
				a + " への切り替えは行われませんでした: この切り替えは許可されていません。",
			}
		}},
		{"unknown-reason", agentSwitchNotApplied, "quota_exceeded", func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the reason is not one this version can show.",
				a + " への切り替えは行われませんでした: この版では表示できない理由です。",
			}
		}},
		{"empty-reason", agentSwitchNotApplied, "", func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the reason is not one this version can show.",
				a + " への切り替えは行われませんでした: この版では表示できない理由です。",
			}
		}},
		{"reason-is-template", agentSwitchNotApplied, "{{.agent}}", func(a string) want {
			return want{
				"The switch to " + a + " was not applied: the reason is not one this version can show.",
				a + " への切り替えは行われませんでした: この版では表示できない理由です。",
			}
		}},
	} {
		t.Run(line.name, func(t *testing.T) {
			for _, agent := range []struct{ name, value string }{
				{"plain", "fallback-agent"},
				{"template", "{{.agent}} {{.reason}} {{if .x}}<a & b>\n"},
				{"japanese", "代替エージェント"},
			} {
				t.Run(agent.name, func(t *testing.T) {
					w := line.want(agent.value)
					if w.en == w.ja {
						t.Fatal("English and Japanese wording are the same")
					}
					for _, language := range []struct{ name, want string }{{"en", w.en}, {"ja", w.ja}} {
						got, err := agentSwitchText(language.name, line.kind, agent.value, line.reason)
						if err != nil {
							t.Fatal(err)
						}
						if got != language.want {
							t.Errorf("%s = %q, want %q", language.name, got, language.want)
						}
						if n := strings.Count(got, agent.value); n != 1 {
							t.Errorf("%s: agent name appears %d times in %q, want once", language.name, n, got)
						}
					}
				})
			}
		})
	}
}

func TestAgentSwitchTextReasonsAreDistinct(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		seen := map[string]string{}
		for _, reason := range []string{agentSwitchNotConfigured, agentSwitchUnavailable, agentSwitchNotAllowed, "unknown"} {
			got, err := agentSwitchText(language, agentSwitchNotApplied, "fallback-agent", reason)
			if err != nil {
				t.Fatal(err)
			}
			if other, dup := seen[got]; dup {
				t.Errorf("%s: reasons %q and %q render the same text %q", language, other, reason, got)
			}
			seen[got] = reason
		}
	}
}

func TestAgentSwitchTextRejectsInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		name, language string
		kind           agentSwitchLine
	}{
		{"empty-language", "", agentSwitchMoved},
		{"upper-language", "JA", agentSwitchPending},
		{"other-language", "fr", agentSwitchNotApplied},
		{"unknown-kind", "en", "moved_back"},
		{"empty-kind", "ja", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := agentSwitchText(tc.language, tc.kind, "fallback-agent", agentSwitchNotAllowed)
			if err == nil || got != "" {
				t.Errorf("got %q, %v; want empty text and error", got, err)
			}
		})
	}
}
