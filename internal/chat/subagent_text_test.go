package chat

import (
	"fmt"
	"testing"
	"time"
)

// These inputs are normalized internal facts, not agent or service output.
var subagentTextNames = []string{"Scout", "", "調査係", "{{.elapsed}} {{.how}} {{.calls}} {{.name}} <&>\nline"}

func TestSubagentTextStarted(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		for i, name := range subagentTextNames {
			t.Run(fmt.Sprintf("%s/name%d", language, i), func(t *testing.T) {
				want := "Subagent " + name + " started."
				if language == "ja" {
					want = "サブエージェント " + name + " を開始しました。"
				}
				got, err := formatSubagentStarted(language, name)
				if err != nil || got != want {
					t.Fatalf("got %q, %v; want %q", got, err, want)
				}
			})
		}
	}
}

func TestSubagentTextEnded(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	endings := []struct {
		kind subagentEndKind
		en   string
		ja   string
	}{
		{subagentEndedNormally, "", ""},
		{subagentEndedWithTurn, " with its turn", "ターンとともに"},
		{subagentEndedWithAgent, " with its agent", "エージェントとともに"},
	}
	durations := []struct {
		elapsed time.Duration
		text    string
	}{
		{-1500 * time.Millisecond, "0m 00s"},
		{-500 * time.Millisecond, "0m 00s"},
		{0, "0m 00s"},
		{999 * time.Millisecond, "0m 00s"},
		{time.Second, "0m 01s"},
		{65999 * time.Millisecond, "1m 05s"},
		{time.Hour + 2*time.Second, "60m 02s"},
	}
	for _, language := range []string{"en", "ja"} {
		for nameIndex, name := range subagentTextNames {
			for _, ending := range endings {
				for _, tools := range []int{0, 1, 2, 123} {
					for _, d := range durations {
						t.Run(fmt.Sprintf("%s/name%d/%s/tools%d/%s", language, nameIndex, ending.kind, tools, d.elapsed), func(t *testing.T) {
							// Compare English directly with the existing producer.
							want := endLine(&subagent{name: name, since: since, tools: tools}, since.Add(d.elapsed), ending.en)
							if language == "ja" {
								want = fmt.Sprintf("サブエージェント %s は %s 後に%s終了しました。ツール呼び出し %d 回。", name, d.text, ending.ja, tools)
							}
							got, err := formatSubagentEnded(language, name, d.elapsed, tools, ending.kind)
							if err != nil || got != want {
								t.Fatalf("got %q, %v; want %q", got, err, want)
							}
						})
					}
				}
			}
		}
	}
}

func TestSubagentTextRejectsInvalidSelection(t *testing.T) {
	for _, language := range []string{"", "fr", "JA"} {
		if got, err := formatSubagentStarted(language, "Scout"); err == nil || got != "" {
			t.Fatalf("start language %q: got %q, %v", language, got, err)
		}
		for _, kind := range []subagentEndKind{subagentEndedNormally, subagentEndedWithTurn, subagentEndedWithAgent} {
			if got, err := formatSubagentEnded(language, "Scout", time.Second, 1, kind); err == nil || got != "" {
				t.Fatalf("end language %q, kind %q: got %q, %v", language, kind, got, err)
			}
		}
	}
	if got, err := formatSubagentEnded("en", "Scout", time.Second, 1, "unknown"); err == nil || got != "" {
		t.Fatalf("invalid end kind: got %q, %v", got, err)
	}
}
