package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

var localSetupStateLabels = map[string]string{
	"instructions_shown": "案内表示済み",
	"requested":          "申請済み",
	"cancelled":          "キャンセル済み",
	"conflict":           "競合",
	"restart_required":   "再起動が必要",
	"ready":              "稼働確認済み",
	"not_ready":          "稼働未確認",
}

func wantLocalSetupState(state, language string) string {
	if language == "ja" {
		if text, ok := localSetupStateLabels[state]; ok {
			return text
		}
	}
	return state
}

// These are normalized fake operation results, not captured service payloads.
// Each known state is displayed even when it does not establish readiness.
func TestDashboardLocalSetupStateLanguage(t *testing.T) {
	states := []string{"instructions_shown", "requested", "cancelled", "conflict", "restart_required", "ready", "not_ready",
		"", "future_state\n{{.ready}}", "ready ", "READY", "pending"}
	for _, lang := range []struct{ name, instance, person, scope, want string }{
		{"default", "", "", "", "en"},
		{"explicit-en", "ja", "en", "ja", "en"},
		{"person-ja-channel-en", "en", "ja", "en", "ja"},
		{"instance-ja-channel-en", "ja", "", "en", "ja"},
		{"no-person-channel-ja", "en", "", "ja", "en"},
	} {
		for _, state := range states {
			t.Run(fmt.Sprintf("%s/%q", lang.name, state), func(t *testing.T) {
				status := control.DashboardSetupStatus{
					Reference: "ds-state", Version: "v-state", Listen: "127.0.0.1:7466",
					State: state, Ready: false,
					// Ready prose must not select a state or authorize a link.
					Message: "The selected running loopback listener was observed.",
				}
				rec := &setupRecord{script: []setupReply{{s: status}}}
				f := newFront(t, workspaces{})
				f.fe.Language = lang.instance
				f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
				f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
				f.fe.API = func(control.Caller) control.API { return setupStub{r: rec} }
				f.command(chanConv, fake.Person(owner), "setup-state", dashboardCommand, surface.Arg{Name: "action", Value: "resume"})
				f.settled(t, chanConv)

				direct := postsIn(f.driver, f.dm())
				if len(direct) != 1 {
					t.Fatalf("direct = %q, want one private status", direct)
				}
				prefix := "Local dashboard setup ds-state\nState: " + state + "\nListen: 127.0.0.1:7466\nVersion: v-state\n"
				if lang.want == "ja" {
					prefix = "ローカルのダッシュボード設定 ds-state\n状態: " + wantLocalSetupState(state, "ja") + "\n待受: 127.0.0.1:7466\nバージョン: v-state\n"
				}
				if !strings.HasPrefix(direct[0], prefix) {
					t.Fatalf("direct = %q, want prefix %q", direct[0], prefix)
				}
				if _, known := localSetupStateLabels[state]; !known || state == "not_ready" {
					want := prefix + status.Message + setupActionsText(lang.want, false)
					if direct[0] != want {
						t.Fatalf("opaque reply = %q, want %q", direct[0], want)
					}
				}
				for _, call := range f.driver.Calls(chanConv) {
					if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
						t.Fatalf("private status reached channel: %q", call.Message.Text)
					}
				}
				rec.mu.Lock()
				defer rec.mu.Unlock()
				if len(rec.requests) != 1 || rec.requests[0].Action != "resume" || rec.links != 0 {
					t.Fatalf("requests=%+v links=%d, want one resume and no link", rec.requests, rec.links)
				}
				if rec.script[0].s != status {
					t.Fatalf("backend status changed: %+v", rec.script[0].s)
				}
			})
		}
	}
}
