package chat

import "testing"

func TestConversationWaitText(t *testing.T) {
	// These are opaque application values, not service payloads. The formatter
	// must neither interpret template actions nor normalize URL bytes.
	const link = "https://example.invalid/t/{{.thread}}?q={{.link}}&raw=%2f%2F#日本語"
	const otherLink = " https://example.invalid/{{if .threads}}/42\n "
	for _, test := range []struct {
		name    string
		running []conversationWaitReference
		en, ja  string
	}{
		{name: "nil"},
		{name: "empty", running: []conversationWaitReference{}},
		{
			name:    "number only",
			running: []conversationWaitReference{{Thread: 42}},
			en:      "thread 42",
			ja:      "スレッド 42",
		},
		{
			name:    "linked",
			running: []conversationWaitReference{{Thread: 7, Link: link}},
			en:      "thread 7 (" + link + ")",
			ja:      "スレッド 7 (" + link + ")",
		},
		{
			name: "mixed ordered references",
			running: []conversationWaitReference{
				{Thread: 42, Link: otherLink},
				{Thread: 7, Link: link},
				{Thread: 42},
				{Thread: 3},
			},
			en: "thread 42 (" + otherLink + "), thread 7 (" + link + "), thread 42, thread 3",
			ja: "スレッド 42 (" + otherLink + "), スレッド 7 (" + link + "), スレッド 42, スレッド 3",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, language := range []struct{ code, want string }{
				{"en", "This waits until another conversation with the supervisor ends its turn. Running: " + test.en + "."},
				{"ja", "スーパーバイザーとの別の会話のターンが終了するまで待機します。実行中: " + test.ja + "。"},
			} {
				t.Run(language.code, func(t *testing.T) {
					got, err := conversationWaitText(language.code, test.running)
					if err != nil {
						t.Fatal(err)
					}
					if got != language.want {
						t.Errorf("got %q, want %q", got, language.want)
					}
				})
			}
		})
	}
}

func TestConversationWaitTextRequiresExplicitLanguage(t *testing.T) {
	for _, language := range []string{"", "fr"} {
		for _, running := range [][]conversationWaitReference{
			nil,
			{{Thread: 42}},
			{{Thread: 7, Link: "https://example.invalid/t/7"}},
		} {
			if got, err := conversationWaitText(language, running); err == nil || got != "" {
				t.Errorf("language %q with %d references: got %q, %v; want empty text and an error", language, len(running), got, err)
			}
		}
	}
}
