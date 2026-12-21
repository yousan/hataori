package chat

import "testing"

// Every outcome line of a supervisor proposal is rendered from the question
// catalog in the language of the scope proposalDone is given: with no
// language set the English lines are byte for byte the ones posted before
// the lines followed a language, and in a ja scope each line is the
// catalog's Japanese text, the not started and not sent result words
// included. The principal, the proposal, thread and deferred numbers, the
// deferred line's outcome word and a stored free-text reason appear byte
// for byte as in the event, in both languages.
func TestProposalDoneLanguageByScope(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		en, ja     string
	}{
		{
			"run of send", `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"run","principal":"alice","target":8}`,
			"Approved by alice: proposal 3 was sent to thread 8.",
			"alice が承認: 提案 3 をスレッド 8 に送信しました。",
		},
		{
			"run of start", `{"request":"proposal-1","number":3,"action":"start","allow":true,"outcome":"run","principal":"alice","target":8}`,
			"Approved by alice: proposal 3 started thread 8.",
			"alice が承認: 提案 3 によりスレッド 8 を開始しました。",
		},
		{
			"refused", `{"request":"proposal-1","number":3,"action":"start","allow":false,"outcome":"refused","principal":"alice"}`,
			"Refused by alice: proposal 3 was not started.",
			"alice が拒否: 提案 3 は開始されませんでした。",
		},
		{
			"busy", `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"busy","principal":"alice","target":8}`,
			"Approved by alice, but thread 8 was running a turn or waiting on a question: proposal 3 was not sent.",
			"alice が承認しましたが、スレッド 8 はターンの実行中または回答待ちのため、提案 3 は送信されませんでした。",
		},
		{
			"ended", `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"ended","principal":"alice","target":8}`,
			"Approved by alice, but the question of thread 8 it answered was no longer open: proposal 3 was not sent.",
			"alice が承認しましたが、回答先のスレッド 8 の質問はすでに終了していたため、提案 3 は送信されませんでした。",
		},
		{
			"closed", `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"closed","principal":"alice","target":8}`,
			"Approved by alice, but thread 8 is closed: proposal 3 was not sent.",
			"alice が承認しましたが、スレッド 8 は閉じられているため、提案 3 は送信されませんでした。",
		},
		{
			"failed with a coded reason", `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed","reason_code":"not_allowed"}`,
			"Approved by alice, but proposal 3 was not sent: not allowed.",
			"alice が承認しましたが、提案 3 は送信されませんでした: 許可されていません。",
		},
		{
			"deferred queued", `{"deferred":9,"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"run","principal":"alice","target":8}`,
			"Approved by alice: deferred instruction 9 is queued for the same worker of thread 8; delivery is not yet confirmed.",
			"alice が承認: 遅延指示 9 をスレッド 8 の同じワーカー宛てにキュー登録しました。配送はまだ確認されていません。",
		},
		{
			// The stored free-text reason is the event's own words in both
			// languages, and so is the deferred line's outcome word.
			"deferred not queued with a stored reason", `{"deferred":9,"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","target":8,"reason":"deferred authorization or target changed"}`,
			"Deferred instruction 9 was not queued: proposal 3 outcome failed. deferred authorization or target changed",
			"遅延指示 9 はキュー登録されませんでした: 提案 3 の結果 failed。deferred authorization or target changed",
		},
	} {
		d := proposalAnswered(t, tc.data)
		if got := (&FrontEnd{}).proposalDone(channel, d); got != tc.en {
			t.Errorf("%s, no language:\n got %q\nwant %q", tc.name, got, tc.en)
		}
		for _, language := range []string{"en", "xx"} {
			if got := (&FrontEnd{Language: language}).proposalDone("", d); got != tc.en {
				t.Errorf("%s, %q:\n got %q\nwant %q", tc.name, language, got, tc.en)
			}
		}
		if got := (&FrontEnd{Language: "ja"}).proposalDone("", d); got != tc.ja {
			t.Errorf("%s, ja instance:\n got %q\nwant %q", tc.name, got, tc.ja)
		}
		f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}}}
		if got := f.proposalDone(channel, d); got != tc.ja {
			t.Errorf("%s, ja scope:\n got %q\nwant %q", tc.name, got, tc.ja)
		}
	}
}

// One front end holds scopes of different languages: the ja scope's proposal
// lines are Japanese while the scope with no language keeps its English
// lines; a scope's language does not leak into another's.
func TestProposalDoneScopeLanguageIsolation(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{
		channel:    {Enabled: true, Language: "ja"},
		otherScope: {Enabled: true},
	}}
	data := `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"run","principal":"alice","target":8}`
	d := proposalAnswered(t, data)
	if got := f.proposalDone(channel, d); got != "alice が承認: 提案 3 をスレッド 8 に送信しました。" {
		t.Errorf("ja scope: got %q", got)
	}
	for scope, want := range map[string]string{
		otherScope: "Approved by alice: proposal 3 was sent to thread 8.",
		"":         "Approved by alice: proposal 3 was sent to thread 8.",
	} {
		if got := f.proposalDone(scope, d); got != want {
			t.Errorf("scope %q: got %q, want %q", scope, got, want)
		}
	}
}
