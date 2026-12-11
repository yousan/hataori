package chat

import (
	"fmt"
	"strings"
	"testing"
)

func TestDashboardOwnerNoticeText(t *testing.T) {
	requester, identity, scope := "name\"\n\\{{.version}}", "chat:\t\x00日本語", "scope\r\""
	route, reference, version := "web{{.scopeQuoted}}", "ref\\\"{{.version}}", "version\n{{.reference}}"
	for _, language := range []string{"en", "ja"} {
		got, err := DashboardOwnerNoticeText(language, requester, identity, scope, route, reference, version)
		if err != nil {
			t.Fatal(err)
		}
		format := "Pending dashboard access request\nRequester: %q\nDistinct surface identity: %q\nRequested scope: %q\nRoute: %s\nRequest: %s\nVersion: %s\nNotification only; no permission was granted. Review this exact reference/version privately with request-review, then approve or deny; use revoke to withdraw approval."
		if language == "ja" {
			format = "保留中のダッシュボード利用申請\n申請者: %q\n個別のチャット識別情報: %q\n申請スコープ: %q\n経路: %s\n申請: %s\nバージョン: %s\n通知のみで、権限は付与されていません。この正確な reference/version を request-review で非公開に確認し、approve または deny を実行してください。承認を取り消すには revoke を使用してください。"
		}
		want := fmt.Sprintf(format, requester, identity, scope, route, reference, version)
		if got != want {
			t.Errorf("%s: notice differs from exact format\ngot: %q\nwant: %q", language, got, want)
		}
	}
	got, err := DashboardOwnerNoticeText("unsupported-private-value", requester, identity, scope, route, reference, version)
	if got != "" || err == nil {
		t.Fatal("unsupported language did not refuse rendering")
	}
	for _, secret := range []string{"unsupported-private-value", requester, identity, scope, route, reference, version} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("formatting error exposed a supplied value")
		}
	}
}
