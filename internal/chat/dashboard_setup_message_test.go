package chat

import (
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Literal backend sentences and translated expectations pin complete replies,
// including the English default, without deriving expectations from the mapper.
func TestDashboardLocalSetupMessageLanguage(t *testing.T) {
	cases := []struct{ state, action, en, ja string }{
		{state: "instructions_shown", action: "help", en: "Plan local-only dashboard setup, inspect its reference and version, then explicitly apply that exact version. Apply saves an exact-source-version loopback setting in instance state; it does not edit config/hataori.json or start a listener. Ask the operator to restart, then resume the same reference. Alternatively merge the proposed loopback listen value into config/hataori.json, preserving all other settings, restart and resume. Any source-file edit invalidates a state-based override. No dashboard or settings page is needed.", ja: "ローカル専用のダッシュボード設定を計画し、参照番号とバージョンを確認して、その正確なバージョンを明示的に適用してください。apply は正確なソースバージョンに結び付けたループバック設定をインスタンスの状態に保存します。config/hataori.json の編集や待受の開始はしません。運用担当者に再起動を依頼し、同じ参照番号で再開してください。別の方法として、他のすべての設定を保持したまま提案されたループバックの listen 値を config/hataori.json に統合し、再起動して再開できます。ソースファイルの編集は状態ベースの上書きを無効にします。ダッシュボードや設定ページは必要ありません。"},
		{state: "requested", action: "plan", en: "Inspect this loopback-only plan, then apply its exact reference/version. Or add the same listen value to config/hataori.json without changing other settings, restart and resume this reference.", ja: "このループバック専用の計画を確認し、正確な reference/version を適用してください。または他の設定を変えずに同じ listen 値を config/hataori.json に追加し、再起動してこの参照番号で再開してください。"},
		{state: "cancelled", action: "cancel", en: "Continuation cancelled. Any already applied setting is retained; cancellation does not undo configuration.", ja: "継続をキャンセルしました。すでに適用された設定は保持されます。キャンセルしても設定は元に戻りません。"},
		{state: "conflict", action: "status", en: "Source configuration changed. Nothing is overwritten; inspect a fresh plan.", ja: "元の設定が変わりました。何も上書きされません。新しい計画を確認してください。"},
		{state: "restart_required", action: "apply", en: "The local setting is applied or present in config. Ask the operator to restart, then resume; no running listener has been verified. Source-file edits invalidate state-based settings.", ja: "ローカル設定は適用済み、または設定ファイルに存在します。運用担当者に再起動を依頼してから再開してください。稼働中の待受はまだ検証されていません。ソースファイルの編集は状態ベースの設定を無効にします。"},
		{state: "ready", action: "status", en: "The selected running loopback listener was observed. Resume can now request your personal sign-in link after another access/listener check.", ja: "選択した稼働中のループバック待受を確認しました。resume では、アクセス権と待受を再確認した後に個人用サインインリンクを申請できます。"},
		{state: "future_state", action: "resume", en: "Opaque backend text: {{.ready}}", ja: "Opaque backend text: {{.ready}}"},
		// Neither an English ready sentence nor a near-match state is readiness.
		{state: "ready ", action: "resume", en: "The selected running loopback listener was observed.", ja: "The selected running loopback listener was observed."},
	}
	for _, lang := range []struct{ name, instance, person, scope, want string }{
		{"default", "", "", "", "en"},
		{"explicit-en", "en", "", "", "en"},
		{"instance-ja", "ja", "", "en", "ja"},
		{"person-ja", "en", "ja", "en", "ja"},
		{"person-en", "ja", "en", "ja", "en"},
	} {
		for _, tc := range cases {
			for _, commands := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/commands=%t", lang.name, tc.state, commands), func(t *testing.T) {
					status := control.DashboardSetupStatus{
						Reference: "ds-7", Version: "v3", Listen: "127.0.0.1:7466",
						State: tc.state, Ready: tc.state == "ready", Message: tc.en,
					}
					if tc.state == "instructions_shown" {
						status.Reference, status.Version, status.Listen = "", "", ""
					}
					rec := &setupRecord{script: []setupReply{{s: status}}}
					f := newFront(t, workspaces{}, func(fe *FrontEnd) {
						fe.Driver.(*fake.Driver).SetLimits(surface.Limits{Commands: commands})
					})
					f.fe.Language = lang.instance
					f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
					f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
					f.fe.API = func(control.Caller) control.API { return setupStub{r: rec} }

					// Exercise both command and text-trigger entry points.
					if commands {
						f.command(chanConv, fake.Person(owner), "local-setup", dashboardCommand, surface.Arg{Name: "action", Value: tc.action})
					} else {
						f.deliver(chanConv, fake.Person(owner), "!go dashboard "+tc.action)
					}
					f.settled(t, chanConv)
					want := tc.en
					if lang.want == "ja" {
						want = tc.ja
					}
					if status.Reference != "" {
						want = setupStatusText(lang.want, status.Reference, wantLocalSetupState(status.State, lang.want), status.Listen, status.Version, want)
					}
					if tc.action == "help" {
						want += "\n\n" + wantDashboardPrivateRouteHelp(lang.want)
					}
					want += setupActionsText(lang.want, commands)
					direct := postsIn(f.driver, f.dm())
					if len(direct) != 1 || direct[0] != want {
						t.Fatalf("direct = %q, want only %q", direct, want)
					}
					for _, call := range f.driver.Calls(chanConv) {
						if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
							t.Fatalf("private setup guidance reached channel: %q", call.Message.Text)
						}
					}
					rec.mu.Lock()
					defer rec.mu.Unlock()
					if len(rec.requests) != 1 || rec.requests[0].Action != tc.action || rec.links != 0 {
						t.Fatalf("requests=%+v links=%d, want one %s operation and no link", rec.requests, rec.links, tc.action)
					}
					assertNoSetupMarker(t, f)
				})
			}
		}
	}
}

func TestLocalDashboardSetupMessageUsesStateOnly(t *testing.T) {
	status := control.DashboardSetupStatus{State: "cancelled", Message: "Opaque replacement prose", Ready: false}
	got := localDashboardSetupMessage(status.State, status.Message, "ja")
	if got != "継続をキャンセルしました。すでに適用された設定は保持されます。キャンセルしても設定は元に戻りません。" {
		t.Fatalf("message = %q", got)
	}
	for _, state := range []string{"", "future_state", "not_ready", "READY", "ready "} {
		if got := localDashboardSetupMessage(state, status.Message, "ja"); got != status.Message {
			t.Fatalf("%q message = %q, want opaque backend text", state, got)
		}
	}
}
