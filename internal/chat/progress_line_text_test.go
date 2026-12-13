package chat

import (
	"testing"
	"time"
)

func TestProgressLineText(t *testing.T) {
	for _, elapsed := range []struct {
		name  string
		value time.Duration
		want  string
	}{
		{"negative", -time.Second, "0m 00s"},
		{"zero", 0, "0m 00s"},
		{"subsecond", time.Second - time.Nanosecond, "0m 00s"},
		{"second", time.Second, "0m 01s"},
		{"before-minute", time.Minute - time.Nanosecond, "0m 59s"},
		{"minute", time.Minute, "1m 00s"},
		{"after-minute", time.Minute + time.Second - time.Nanosecond, "1m 00s"},
		{"before-hour", time.Hour - time.Nanosecond, "59m 59s"},
		{"hour", time.Hour, "60m 00s"},
		{"after-hour", time.Hour + time.Second - time.Nanosecond, "60m 00s"},
		{"hour-and-minute", time.Hour + time.Minute + time.Second, "61m 01s"},
	} {
		t.Run(elapsed.name, func(t *testing.T) {
			for _, tools := range []struct {
				name   string
				values []string
				last   string
			}{
				{"nil", nil, ""},
				{"empty", []string{}, ""},
				{"one", []string{"shell"}, "shell"},
				{"multiple", []string{"first", "middle", "last"}, "last"},
				{"japanese", []string{"検索"}, "検索"},
				{"literal", []string{"first", "検索 {{.elapsed}} {{.tool}} {{if .x}} & <tool>\n"}, "検索 {{.elapsed}} {{.tool}} {{if .x}} & <tool>\n"},
				{"blank", []string{""}, ""},
				{"blank-last", []string{"first", ""}, ""},
				{"whitespace", []string{"  "}, "  "},
			} {
				t.Run(tools.name, func(t *testing.T) {
					legacyTools := make([]tool, len(tools.values))
					for i, name := range tools.values {
						legacyTools[i] = tool{name: name}
					}
					for _, language := range []string{"en", "ja"} {
						t.Run(language, func(t *testing.T) {
							want := "Still working: " + elapsed.want + " without output."
							if language == "ja" {
								want = "作業中: " + elapsed.want + " の間、出力がありません。"
							}
							if len(tools.values) > 0 {
								if language == "ja" {
									want += tools.last + " を実行中です。"
								} else {
									want += " Running " + tools.last + "."
								}
							}
							got, err := progressLineText(language, elapsed.value, tools.values)
							if err != nil {
								t.Fatal(err)
							}
							if got != want {
								t.Errorf("progressLineText = %q, want %q", got, want)
							}
							if language == "en" {
								if legacy := progressText(elapsed.value, legacyTools); got != legacy {
									t.Errorf("English = %q, progressText = %q", got, legacy)
								}
							}
						})
					}
				})
			}
		})
	}
}

func TestProgressLineTextRejectsInvalidLanguage(t *testing.T) {
	for _, language := range []string{"", "JA", "fr"} {
		for _, tools := range [][]string{nil, {"shell"}} {
			got, err := progressLineText(language, time.Minute, tools)
			if err == nil || got != "" {
				t.Errorf("language %q, tools %q: got %q, %v; want empty text and error", language, tools, got, err)
			}
		}
	}
}
