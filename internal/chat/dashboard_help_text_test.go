package chat

import (
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Keep full Japanese expectations independent of the catalog renderer so a
// missing clause or an English substitution cannot silently change the oracle.
const dashboardPrivateRouteHelpJA = `このインスタンスのマシン: hataori が動いているマシンでインスタンスの localhost URL を開いてください。localhost はブラウザーが動いている端末自身を指します。
別のコンピューター: その端末で hataori と SSH が利用できる場合、インスタンス側のルートパスを指定して hataori connect <instance-ssh-host> --root <instance-root> を実行するか、運用担当者に SSH 転送を相談してください。SSH 転送された localhost URL は転送を実行しているクライアントのコンピューターで利用できます。接続を開いたままにしてください。電話用の URL ではありません。
電話: このインスタンス用に設定され、電話から到達可能なプライベート VPN または内部 HTTPS ダッシュボードのアドレスを運用担当者に確認してください。電話上の SSH や特定の VPN 製品は必須ではありません。
この案内はリモート到達性を検証せず、アクセス権を付与せず、経路も設定しません。待受やプロキシを開始しません。経路を非公開に保ち、他の人の個人用サインインリンクを転送しないでください。`

const dashboardSetupHelpJA = `ローカル専用で設定するには、既存の dashboard.web 設定を保持したまま、このインスタンスの config/hataori.json に "dashboard": {"listen": "127.0.0.1:7466"} を追加または統合し、設定を適用してインスタンスを再起動するよう運用担当者に依頼してください。この申請は設定を変更せず、待受も開始しません。インスタンスのホスト上で hataori signin --root <instance-root> を実行するとローカルの待受を確認できます。hataori signin --web --root <instance-root> は明示的に選択した web の設定を維持します。チャットで設定の案内を得るには %s を使用してください。設定後は %s をもう一度使用して選択した待受を確認し、個人用リンクを申請してください。これだけでは別の端末からのアクセスを検証できません。

`

// wantDashboardSetupHelp is the setup help a requester in language should
// get: the English reference, or the fixed Japanese above.
func wantDashboardSetupHelp(f *FrontEnd, language string) string {
	if language != "ja" {
		return dashboardSetupHelp(f)
	}
	help, again := "このボットの dashboard コマンドで action に help を指定", "このボットの dashboard コマンド"
	if !f.Driver.Limits().Commands {
		help, again = f.Trigger+" dashboard help", f.Trigger+" dashboard"
	}
	return fmt.Sprintf(dashboardSetupHelpJA, help, again) + dashboardPrivateRouteHelpJA
}

// wantDashboardPrivateRouteHelp is the private-route help in language.
func wantDashboardPrivateRouteHelp(language string) string {
	if language != "ja" {
		return dashboardPrivateRouteHelp()
	}
	return dashboardPrivateRouteHelpJA
}

func TestRenderDashboardSetupHelp(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		for _, commands := range []bool{false, true} {
			for _, trigger := range []string{"!go", "", "織る", `{{.helpCommand}} {{.againCommand}} {{.privateRouteHelp}} {{.trigger}} {{printf "%s" "literal"}}`} {
				t.Run(fmt.Sprintf("%s/commands=%t/trigger=%q", language, commands, trigger), func(t *testing.T) {
					driver := fake.New()
					driver.SetLimits(surface.Limits{Commands: commands})
					front := &FrontEnd{Driver: driver, Trigger: trigger}
					want := dashboardSetupHelp(front)
					if language == "ja" {
						help, again := "このボットの dashboard コマンドで action に help を指定", "このボットの dashboard コマンド"
						if !commands {
							help, again = trigger+" dashboard help", trigger+" dashboard"
						}
						want = fmt.Sprintf(dashboardSetupHelpJA, help, again) + dashboardPrivateRouteHelpJA
					}
					got, err := renderDashboardSetupHelp(language, commands, trigger)
					if err != nil {
						t.Fatal(err)
					}
					if got != want {
						t.Fatalf("setup help differs:\ngot:  %q\nwant: %q", got, want)
					}
				})
			}
		}
	}
}

func TestRenderDashboardPrivateRouteHelp(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			want := dashboardPrivateRouteHelp()
			if language == "ja" {
				want = dashboardPrivateRouteHelpJA
			}
			got, err := renderDashboardPrivateRouteHelp(language)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("private route help differs:\ngot:  %q\nwant: %q", got, want)
			}
		})
	}
}

func TestRenderDashboardHelpRequiresExplicitLanguage(t *testing.T) {
	for _, language := range []string{"", "EN", "ja-JP", "fr"} {
		t.Run(language, func(t *testing.T) {
			for _, commands := range []bool{false, true} {
				if got, err := renderDashboardSetupHelp(language, commands, "!go"); err == nil || got != "" {
					t.Errorf("setup commands=%t: got %q, %v; want empty text and error", commands, got, err)
				}
			}
			if got, err := renderDashboardPrivateRouteHelp(language); err == nil || got != "" {
				t.Errorf("private route: got %q, %v; want empty text and error", got, err)
			}
		})
	}
}
