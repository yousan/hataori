package chat

import (
	"errors"
	"testing"
)

// The English expectations are the producers' current words in
// internal/dashboardsetup (access.go, decisions.go), copied byte for byte.
// The Japanese ones are written out independently of the catalog loader.
const (
	enQueueFull            = "Pending request capacity is full. This request was not recorded; retry later. Access has not been granted."
	enRecorded             = "Request recorded only. Dashboard sign-in requires the current owner's explicit decision; notification alone grants nothing. Use request-status or request-resume with this bot. Edited commands keep their first intent; send a new request to change it."
	enSuperseded           = "This request version was superseded by a changed intent. No permission was granted."
	enAuthorizationChanged = "Current authorization changed. This approval is no longer usable; no link was issued."
	enConfigurationChanged = "Current configuration or authorization changed. Send a fresh request; this old version cannot notify or grant access."
	enIntentChanged        = "Authorization changed after this intent. It remains recorded, but cannot notify or grant access; submit a fresh request."
	enApproved             = "Approved for this distinct identity and scope only. Resume explicitly for a newly revalidated personal link."
	enDurable              = "This exact request's decision is durable. Approval adds no scope or owner capability and does not prove listener readiness. The requester must resume privately for a revalidated personal link."
	enListenerNotReady     = " The selected listener is not observed serving. Ask the operator to check it, then resume this same request."
	enDeferred             = " Owner notification is deferred; resume at or after retry_at. Status alone sends nothing."
	enDeliveryUnknown      = " Owner delivery is unconfirmed. It is not automatically repeated after restart or ambiguous failure; an operator must check delivery. The pending request is retained."
	enRetryExhausted       = " Owner notification retry limit reached. Delivery is not confirmed; the pending request is retained."

	jaQueueFull            = "保留申請の上限に達しています。この申請は記録されませんでした。後で再試行してください。アクセスは許可されていません。"
	jaRecorded             = "申請の記録だけが完了しました。ダッシュボードへのサインインには現在の所有者による明示的な判断が必要で、通知だけでは何も許可されません。このボットで request-status または request-resume を使用してください。編集されたコマンドは最初の意図を保持します。意図を変更するには新しく申請してください。"
	jaSuperseded           = "この申請バージョンは意図の変更によって置き換えられました。権限は付与されていません。"
	jaAuthorizationChanged = "現在の権限が変わりました。この承認はもう利用できず、リンクは発行されませんでした。"
	jaConfigurationChanged = "現在の設定または権限が変わりました。新しく申請してください。この古いバージョンでは通知もアクセス許可もできません。"
	jaIntentChanged        = "この意図の記録後に権限が変わりました。記録は保持されていますが、通知もアクセス許可もできません。新しく申請してください。"
	jaApproved             = "この個別の識別情報とスコープに対してだけ承認されています。再検証された新しい個人用リンクを得るには、明示的に再開してください。"
	jaDurable              = "この正確な申請に対する判断は永続化されています。承認はスコープや所有者の権限を追加せず、待受の稼働も証明しません。申請者が非公開で再開し、再検証された個人用リンクを取得する必要があります。"
	jaListenerNotReady     = " 選択した待受の稼働は確認できていません。運用担当者に確認を依頼し、この同じ申請を再開してください。"
	jaDeferred             = " 所有者への通知は延期されています。retry_at 以降に再開してください。status だけでは何も送信されません。"
	jaDeliveryUnknown      = " 所有者への配信は未確認です。再起動や結果不明の失敗後に自動で繰り返されません。運用担当者が配信を確認する必要があります。保留申請は保持されています。"
	jaRetryExhausted       = " 所有者への通知の再試行上限に達しました。配信は未確認です。保留申請は保持されています。"
)

func enTerminal(decision string) string {
	return "This request is " + decision + ". It cannot send another owner notice or reuse a denied/revoked approval."
}

func jaTerminal(decision string) string {
	return "この申請は " + decision + " です。所有者への追加通知や、拒否済み・取り消し済みの承認の再利用はできません。"
}

func explanationSuffixes(s ...accessExplanationSuffix) []accessExplanationSuffix { return s }

func TestAccessExplanationProducerBranches(t *testing.T) {
	cases := []struct {
		name   string
		x      accessExplanation
		en, ja string
	}{
		// handleAccess: the queue refused a new request.
		{"queue full", accessExplanation{Base: accessExplanationQueueFull}, enQueueFull, jaQueueFull},
		// handleAccess: a pending request with no notice state to add.
		{"recorded", accessExplanation{Base: accessExplanationRecorded}, enRecorded, jaRecorded},
		{"recorded deferred", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes(accessExplanationDeferred)}, enRecorded + enDeferred, jaRecorded + jaDeferred},
		{"recorded delivery unknown", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes(accessExplanationDeliveryUnknown)}, enRecorded + enDeliveryUnknown, jaRecorded + jaDeliveryUnknown},
		{"recorded retry exhausted", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes(accessExplanationRetryExhausted)}, enRecorded + enRetryExhausted, jaRecorded + jaRetryExhausted},
		{"superseded", accessExplanation{Base: accessExplanationSuperseded}, enSuperseded, jaSuperseded},
		// handleAccess: an approval that no longer verifies.
		{"authorization changed", accessExplanation{Base: accessExplanationAuthorizationChanged}, enAuthorizationChanged, jaAuthorizationChanged},
		// handleAccess: configuration changed before the notice.
		{"configuration changed", accessExplanation{Base: accessExplanationConfigurationChanged}, enConfigurationChanged, jaConfigurationChanged},
		{"configuration changed delivery unknown", accessExplanation{Base: accessExplanationConfigurationChanged, Suffixes: explanationSuffixes(accessExplanationDeliveryUnknown)}, enConfigurationChanged + enDeliveryUnknown, jaConfigurationChanged + jaDeliveryUnknown},
		// handleAccess: authorization changed after the notice.
		{"intent changed", accessExplanation{Base: accessExplanationIntentChanged}, enIntentChanged, jaIntentChanged},
		{"intent changed retry exhausted", accessExplanation{Base: accessExplanationIntentChanged, Suffixes: explanationSuffixes(accessExplanationRetryExhausted)}, enIntentChanged + enRetryExhausted, jaIntentChanged + jaRetryExhausted},
		{"approved", accessExplanation{Base: accessExplanationApproved}, enApproved, jaApproved},
		{"approved listener not ready", accessExplanation{Base: accessExplanationApproved, Suffixes: explanationSuffixes(accessExplanationListenerNotReady)}, enApproved + enListenerNotReady, jaApproved + jaListenerNotReady},
		{"terminal denied", accessExplanation{Base: accessExplanationTerminal, Decision: "denied"}, enTerminal("denied"), jaTerminal("denied")},
		{"terminal revoked", accessExplanation{Base: accessExplanationTerminal, Decision: "revoked"}, enTerminal("revoked"), jaTerminal("revoked")},
		// decisionStatus: the owner's private decision reply.
		{"durable", accessExplanation{Base: accessExplanationDurable}, enDurable, jaDurable},
	}
	for _, c := range cases {
		for _, l := range []struct{ language, want string }{{"en", c.en}, {"ja", c.ja}} {
			got, err := renderAccessExplanation(l.language, c.x)
			if err != nil {
				t.Fatalf("%s/%s: %v", c.name, l.language, err)
			}
			if got != l.want {
				t.Errorf("%s/%s:\n got %q\nwant %q", c.name, l.language, got, l.want)
			}
		}
	}
}

func TestAccessExplanationSuffixOrderKept(t *testing.T) {
	x := accessExplanation{Base: accessExplanationIntentChanged, Suffixes: explanationSuffixes(accessExplanationRetryExhausted, accessExplanationDeferred)}
	got, err := renderAccessExplanation("en", x)
	if err != nil {
		t.Fatal(err)
	}
	if want := enIntentChanged + enRetryExhausted + enDeferred; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// The decision is caller text: inserted once as it is, never read as a
// template or translated by guessing.
func TestAccessExplanationOpaqueDecision(t *testing.T) {
	for _, decision := range []string{"{{.decision}}", "approved", "取り消し済み"} {
		for _, l := range []struct {
			language string
			want     func(string) string
		}{{"en", enTerminal}, {"ja", jaTerminal}} {
			got, err := renderAccessExplanation(l.language, accessExplanation{Base: accessExplanationTerminal, Decision: decision})
			if err != nil {
				t.Fatalf("%q/%s: %v", decision, l.language, err)
			}
			if want := l.want(decision); got != want {
				t.Errorf("%q/%s:\n got %q\nwant %q", decision, l.language, got, want)
			}
		}
	}
}

func TestAccessExplanationRefusals(t *testing.T) {
	cases := []struct {
		name     string
		language string
		x        accessExplanation
		want     error
	}{
		{"empty language", "", accessExplanation{Base: accessExplanationRecorded}, errAccessExplanationLanguage},
		{"upper-case language", "EN", accessExplanation{Base: accessExplanationRecorded}, errAccessExplanationLanguage},
		{"other language", "fr", accessExplanation{Base: accessExplanationRecorded}, errAccessExplanationLanguage},
		{"empty base", "en", accessExplanation{}, errAccessExplanationBase},
		{"unknown base", "ja", accessExplanation{Base: "pending"}, errAccessExplanationBase},
		{"suffix as base", "en", accessExplanation{Base: "deferred"}, errAccessExplanationBase},
		{"unknown suffix", "en", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes("delivered")}, errAccessExplanationSuffix},
		{"empty suffix", "ja", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes("")}, errAccessExplanationSuffix},
		{"base as suffix", "en", accessExplanation{Base: accessExplanationApproved, Suffixes: explanationSuffixes("approved")}, errAccessExplanationSuffix},
		{"repeated suffix", "en", accessExplanation{Base: accessExplanationRecorded, Suffixes: explanationSuffixes(accessExplanationDeferred, accessExplanationDeferred)}, errAccessExplanationSuffix},
		{"terminal without decision", "en", accessExplanation{Base: accessExplanationTerminal}, errAccessExplanationDecision},
		{"decision on another base", "en", accessExplanation{Base: accessExplanationApproved, Decision: "approved"}, errAccessExplanationDecision},
	}
	for _, c := range cases {
		got, err := renderAccessExplanation(c.language, c.x)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if got != "" {
			t.Errorf("%s: text %q returned with a refusal", c.name, got)
		}
	}
}
