package chat

import (
	"strings"
	"testing"
)

// failedTurnReasons are the reason words a failed turn ends with and the
// line each gets, as the English and the catalog's Japanese: the English
// is what failureLine built before the lines were rendered from the
// catalog (#3003), kept here so that the English stays byte-identical.
// The reason words map to fixed lines; only the language changes.
var failedTurnReasons = []struct{ reason, en, ja string }{
	{"unavailable", "The turn failed: the provider is unavailable.", "ターンが失敗しました。プロバイダーを利用できません。"},
	{"limit", "The turn failed: the usage limit was reached.", "ターンが失敗しました。使用量の上限に達しました。"},
	{"login", "The turn failed: the agent is not logged in.", "ターンが失敗しました。エージェントがログインしていません。"},
	{"crashed", "The turn failed: the agent crashed.", "ターンが失敗しました。エージェントがクラッシュしました。"},
	{"", "The turn failed: error.", "ターンが失敗しました。エラーが発生しました。"},
	{"api_error", "The turn failed: error (api_error).", "ターンが失敗しました。エラーが発生しました（api_error）。"},
	{"{{.reason}}", "The turn failed: error ({{.reason}}).", "ターンが失敗しました。エラーが発生しました（{{.reason}}）。"},
}

// scopeLanguage sets the language of a scope, as a deployment would.
func scopeLanguage(language string) func(*FrontEnd) {
	return func(fe *FrontEnd) {
		s := fe.Scopes[channel]
		s.Language = language
		fe.Scopes[channel] = s
	}
}

// A failed turn's one line reads in the language of the event's scope:
// the catalog's Japanese in a scope set to ja, English in a scope with no
// language and in a scope whose language is set elsewhere. With no
// language set anywhere, every line is byte-identical to the English the
// lines were before (#3003), with and without the provider's detail. The
// unknown reason and the detail are passed through as they are, the
// detail on its own line after the line, in both languages.
func TestFailedTurnLinesFollowScopeLanguage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		languages map[string]string // by scope
	}{{"no language", nil}, {"ja on the scope", map[string]string{channel: "ja"}}, {"ja on another scope", map[string]string{"off": "ja"}}} {
		for _, detail := range []string{"", "provider next step"} {
			name := tc.name
			if detail != "" {
				name += ", with detail"
			}
			t.Run(name, func(t *testing.T) {
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					for scope, language := range tc.languages {
						s := fe.Scopes[scope]
						s.Language = language
						fe.Scopes[scope] = s
					}
				})
				id, _ := f.started(t)
				f.showing(t)
				for i, r := range failedTurnReasons {
					d := map[string]any{"turn": i + 1, "by": "caller", "outcome": "failure", "background": 0}
					if r.reason != "" {
						d["reason"] = r.reason
					}
					if detail != "" {
						d["detail"] = detail
					}
					f.event(t, id, "turn_ended", d)
				}
				var want []string
				want = append(want, "the prompt")
				for _, r := range failedTurnReasons {
					line := r.en
					if tc.languages[channel] == "ja" {
						line = r.ja
					}
					if detail != "" {
						line += "\n" + detail
					}
					want = append(want, line)
				}
				if got := texts(f.postedUntil(t, id, want[len(want)-1])); got != strings.Join(want, "|") {
					t.Fatalf("posts %q, want %q", got, strings.Join(want, "|"))
				}
			})
		}
	}
}

// The line a stopped turn gets names the person whose Stop ended it, in
// the language of the event's scope: "Stopped by <person>." with no
// language set, byte-identical to the line before (#3003), and the
// catalog's Japanese in a scope set to ja. The name is passed through as
// it is, in both languages.
func TestStoppedByLineFollowsScopeLanguage(t *testing.T) {
	const who = `ada {{.who}}`
	for _, tc := range []struct{ name, language, reason, want string }{
		{"no language", "", "interrupted", "Stopped by ada {{.who}}."},
		{"ja", "ja", "interrupted", "ada {{.who}} がターンを停止しました。"},
		{"no language, stopped", "", "stopped", "Stopped by ada {{.who}}."},
		{"ja, stopped", "ja", "stopped", "ada {{.who}} がターンを停止しました。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, scopeLanguage(tc.language))
			id, _ := f.started(t)
			// The turn the runner stored, stopped by ada.
			if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (700, ?, 'fake', 'idle', 0, 0)`, int64(id)); err != nil {
				t.Fatal(err)
			}
			if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO turns (id, session_id, started_by, started_at, stopped_by, status, reason) VALUES (1, 700, 'owner', 0, ?, 'stopped', ?)`, who, tc.reason); err != nil {
				t.Fatal(err)
			}
			f.showing(t)
			f.event(t, id, "turn_ended", map[string]any{"turn": 1, "by": "caller", "outcome": "failure", "background": 0, "reason": tc.reason})
			if got := texts(f.postedUntil(t, id, tc.want)); got != "the prompt|"+tc.want {
				t.Fatalf("posts %q, want %q", got, "the prompt|"+tc.want)
			}
		})
	}
}
