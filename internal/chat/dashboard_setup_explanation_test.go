package chat

import "testing"

// Literal expectations pin the existing English bytes and Japanese translation,
// independently of the formatter and its catalog lookup.
func TestDashboardSetupExplanation(t *testing.T) {
	tests := []struct {
		name string
		kind dashboardSetupExplanationKind
		en   string
		ja   string
	}{
		{
			name: "plan_help",
			kind: dashboardSetupExplanationPlanHelp,
			en:   "Plan local-only dashboard setup, inspect its reference and version, then explicitly apply that exact version. Apply saves an exact-source-version loopback setting in instance state; it does not edit config/hataori.json or start a listener. Ask the operator to restart, then resume the same reference. Alternatively merge the proposed loopback listen value into config/hataori.json, preserving all other settings, restart and resume. Any source-file edit invalidates a state-based override. No dashboard or settings page is needed.",
			ja:   "ローカル専用のダッシュボード設定を計画し、参照番号とバージョンを確認して、その正確なバージョンを明示的に適用してください。apply は正確なソースバージョンに結び付けたループバック設定をインスタンスの状態に保存します。config/hataori.json の編集や待受の開始はしません。運用担当者に再起動を依頼し、同じ参照番号で再開してください。別の方法として、他のすべての設定を保持したまま提案されたループバックの listen 値を config/hataori.json に統合し、再起動して再開できます。ソースファイルの編集は状態ベースの上書きを無効にします。ダッシュボードや設定ページは必要ありません。",
		},
		{
			name: "requested",
			kind: dashboardSetupExplanationRequested,
			en:   "Inspect this loopback-only plan, then apply its exact reference/version. Or add the same listen value to config/hataori.json without changing other settings, restart and resume this reference.",
			ja:   "このループバック専用の計画を確認し、正確な reference/version を適用してください。または他の設定を変えずに同じ listen 値を config/hataori.json に追加し、再起動してこの参照番号で再開してください。",
		},
		{
			name: "cancelled",
			kind: dashboardSetupExplanationCancelled,
			en:   "Continuation cancelled. Any already applied setting is retained; cancellation does not undo configuration.",
			ja:   "継続をキャンセルしました。すでに適用された設定は保持されます。キャンセルしても設定は元に戻りません。",
		},
		{
			name: "conflict",
			kind: dashboardSetupExplanationConflict,
			en:   "Source configuration changed. Nothing is overwritten; inspect a fresh plan.",
			ja:   "元の設定が変わりました。何も上書きされません。新しい計画を確認してください。",
		},
		{
			name: "restart_required",
			kind: dashboardSetupExplanationRestartRequired,
			en:   "The local setting is applied or present in config. Ask the operator to restart, then resume; no running listener has been verified. Source-file edits invalidate state-based settings.",
			ja:   "ローカル設定は適用済み、または設定ファイルに存在します。運用担当者に再起動を依頼してから再開してください。稼働中の待受はまだ検証されていません。ソースファイルの編集は状態ベースの設定を無効にします。",
		},
		{
			name: "ready",
			kind: dashboardSetupExplanationReady,
			en:   "The selected running loopback listener was observed. Resume can now request your personal sign-in link after another access/listener check.",
			ja:   "選択した稼働中のループバック待受を確認しました。resume では、アクセス権と待受を再確認した後に個人用サインインリンクを申請できます。",
		},
	}
	for _, tt := range tests {
		for _, language := range []string{"en", "ja"} {
			t.Run(tt.name+"/"+language, func(t *testing.T) {
				want := tt.en
				if language == "ja" {
					want = tt.ja
				}
				got, err := dashboardSetupExplanation(tt.kind, language)
				if err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Fatalf("explanation = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestDashboardSetupExplanationRefusesUnknownKind(t *testing.T) {
	for _, kind := range []dashboardSetupExplanationKind{
		"", "unknown", "approved", "applied", "not_ready", "ready ", "READY",
		"dashboard.setup.ready",
		"The selected running loopback listener was observed.",
	} {
		for _, language := range []string{"en", "ja"} {
			t.Run(string(kind)+"/"+language, func(t *testing.T) {
				got, err := dashboardSetupExplanation(kind, language)
				if err == nil || got != "" {
					t.Fatalf("unknown kind returned (%q, %v), want empty text and error", got, err)
				}
			})
		}
	}
}

func TestDashboardSetupExplanationRefusesInvalidLanguage(t *testing.T) {
	for _, kind := range []dashboardSetupExplanationKind{
		dashboardSetupExplanationPlanHelp, dashboardSetupExplanationRequested,
		dashboardSetupExplanationCancelled, dashboardSetupExplanationConflict,
		dashboardSetupExplanationRestartRequired, dashboardSetupExplanationReady,
	} {
		for _, language := range []string{"", "fr", "EN", "JA", "ja-JP", "en ", " ja", "en\n"} {
			t.Run(string(kind)+"/"+language, func(t *testing.T) {
				got, err := dashboardSetupExplanation(kind, language)
				if err == nil || got != "" {
					t.Fatalf("invalid language returned (%q, %v), want empty text and error", got, err)
				}
			})
		}
	}
}
