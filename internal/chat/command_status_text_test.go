package chat

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

var (
	statusAt    = time.Date(2026, 3, 4, 14, 5, 6, 0, time.FixedZone("JST", 9*3600))
	statusKnown = time.Date(2026, 3, 4, 4, 0, 0, 0, time.FixedZone("EST", -5*3600))
)

func statusDown(lastKnown bool) *control.MachineAvailability {
	a := &control.MachineAvailability{State: "unreachable", At: statusAt, Reason: "ssh: {{.reason}} refused"}
	if lastKnown {
		a.LastKnownAt = &statusKnown
	}
	return a
}

// statusThreads is every branch of one thread's status, and the values that
// must be passed through as they are.
func statusThreads() map[string]control.ThreadInfo {
	ts := map[string]control.ThreadInfo{
		"bare":              {ID: 1, State: control.Idle},
		"ready":             {ID: 2, State: control.Running, Availability: &control.MachineAvailability{State: "ready", At: statusAt}},
		"unavailable":       {ID: 3, State: control.Asleep, Availability: statusDown(false)},
		"unavailable_known": {ID: 4, State: control.Waiting, Availability: statusDown(true), Machine: "gpu-1"},
		"placement":         {ID: 5, State: control.Creating, PlacementPending: true, PlacementReason: "no machine has {{.machine}} free", Machine: "ignored"},
		"placement_empty":   {ID: 6, State: control.Creating, PlacementPending: true},
		"machine":           {ID: 7, State: control.Failed, Machine: "{{.machine}}"},
		"model":             {ID: 8, State: control.Idle, Model: "model-large-1"},
		"model_effort":      {ID: 9, State: control.Idle, Model: "model-small-2", Effort: "high"},
		"effort_only":       {ID: 10, State: control.Idle, Effort: "high"},
		"last":              {ID: 11, State: control.Running, Last: "done: {{.last}}"},
		"closed":            {ID: 12, State: control.Closed},
		"removed":           {ID: 13, State: control.Removed},
		"unknown":           {ID: 14, State: "hibernating"},
		"unknown_case":      {ID: 15, State: "Idle"},
		"unknown_template":  {ID: 16, State: "{{.state}}"},
		"everything": {ID: 17, State: control.Waiting, Availability: statusDown(true), Machine: "m",
			Model: "mod", Effort: "low", Last: "last line", Title: "a\nb"},
	}
	return ts
}

// In en every branch is byte for byte what threadStatus writes.
func TestRenderThreadStatusEnglishMatchesThreadStatus(t *testing.T) {
	for name, th := range statusThreads() {
		got, err := renderThreadStatus("en", th)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := threadStatus(th); got != want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, want)
		}
	}
}

func TestRenderThreadStatusJapanese(t *testing.T) {
	ts := statusThreads()
	for name, want := range map[string]string{
		"bare":              "スレッド #1: 待機中",
		"ready":             "スレッド #2: 実行中",
		"unavailable":       "スレッド #3: 2026-03-04T05:05:06Z 以降 unreachable。最後に確認した状態: 休止中\nマシンを利用できません: ssh: {{.reason}} refused",
		"unavailable_known": "スレッド #4: 2026-03-04T05:05:06Z 以降 unreachable。最後に確認した状態: 応答待ち（確認日時: 2026-03-04T09:00:00Z）\nマシン: gpu-1\nマシンを利用できません: ssh: {{.reason}} refused",
		"placement":         "スレッド #5: 作成中\nマシンへの割り当て待ち: no machine has {{.machine}} free",
		"placement_empty":   "スレッド #6: 作成中\nマシンへの割り当て待ち: ",
		"machine":           "スレッド #7: 失敗\nマシン: {{.machine}}",
		"model":             "スレッド #8: 待機中\nモデル: model-large-1",
		"model_effort":      "スレッド #9: 待機中\nモデル: model-small-2、推論の強度 high",
		"effort_only":       "スレッド #10: 待機中",
		"last":              "スレッド #11: 実行中\n直近の出力: done: {{.last}}",
		"closed":            "スレッド #12: 終了済み",
		"removed":           "スレッド #13: 削除済み",
		"unknown":           "スレッド #14: hibernating",
		"unknown_case":      "スレッド #15: Idle",
		"unknown_template":  "スレッド #16: {{.state}}",
		"everything":        "スレッド #17: 2026-03-04T05:05:06Z 以降 unreachable。最後に確認した状態: 応答待ち（確認日時: 2026-03-04T09:00:00Z）\nマシン: m\nマシンを利用できません: ssh: {{.reason}} refused\nモデル: mod、推論の強度 low\n直近の出力: last line",
	} {
		got, err := renderThreadStatus("ja", ts[name])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, want)
		}
	}
	if len(ts) != 17 {
		t.Fatalf("%d cases, the table above has 17", len(ts))
	}
}

// statusOpen is n open threads numbered from first, oldest first.
func statusOpen(first, n int) []control.ThreadInfo {
	var ts []control.ThreadInfo
	for i := range n {
		ts = append(ts, control.ThreadInfo{ID: control.ThreadID(first + i), State: control.Idle, Title: "t"})
	}
	return ts
}

func statusLists() map[string][]control.ThreadInfo {
	th := statusThreads()
	return map[string][]control.ThreadInfo{
		"none":        nil,
		"only_closed": {th["closed"], th["removed"]},
		"one":         {th["bare"]},
		"max":         statusOpen(1, statusMax),
		"max_plus_1":  statusOpen(1, statusMax+1),
		"max_plus_5_closed": append(append(statusOpen(1, 3), th["closed"]),
			append(statusOpen(4, statusMax+2), th["removed"])...),
		"order": {{ID: 9, State: control.Idle}, {ID: 3, State: control.Running}, {ID: 5, State: control.Asleep}},
		"rows": {th["unavailable"], th["unavailable_known"], th["placement"], th["machine"], th["unknown"],
			th["unknown_template"], th["ready"],
			{ID: 20, State: control.Idle, Title: "first line\nsecond {{.title}}"},
			{ID: 21, State: control.Idle, Title: "\nonly second"},
			{ID: 22, State: control.Idle, Title: "{{.title}}", Machine: "box"},
			{ID: 23, State: control.Running, Availability: statusDown(false), PlacementPending: true, Title: "x"},
			th["closed"]},
	}
}

// In en every list is byte for byte what channelStatus writes, so dropping
// the bound or the count, or keeping the oldest instead of the newest, fails.
func TestRenderChannelStatusEnglishMatchesChannelStatus(t *testing.T) {
	for name, ts := range statusLists() {
		got, err := renderChannelStatus("en", ts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := channelStatus(ts); got != want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, want)
		}
	}
}

func TestRenderChannelStatusJapanese(t *testing.T) {
	lists := statusLists()
	render := func(name string) string {
		t.Helper()
		got, err := renderChannelStatus("ja", lists[name])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return got
	}
	for name, want := range map[string]string{
		"none":        "ここに開いているスレッドはありません。",
		"only_closed": "ここに開いているスレッドはありません。\nほかに終了済み 2 件。",
		"one":         "ここのスレッド:\n#1 待機中",
		"order":       "ここのスレッド:\n#9 待機中\n#3 実行中\n#5 休止中",
		"rows": "ここのスレッド:" +
			"\n#3 2026-03-04T05:05:06Z 以降 unreachable（最後に確認した状態: 休止中）（マシンを利用できません）" +
			"\n#4 2026-03-04T05:05:06Z 以降 unreachable（最後に確認した状態: 応答待ち）、マシン gpu-1（マシンを利用できません）" +
			"\n#5 作成中（割り当て待ち）" +
			"\n#7 失敗、マシン {{.machine}}" +
			"\n#14 hibernating" +
			"\n#16 {{.state}}" +
			"\n#2 実行中" +
			"\n#20 待機中: first line" +
			"\n#21 待機中" +
			"\n#22 待機中、マシン box: {{.title}}" +
			"\n#23 2026-03-04T05:05:06Z 以降 unreachable（最後に確認した状態: 実行中）（割り当て待ち）（マシンを利用できません）: x" +
			"\nほかに終了済み 1 件。",
	} {
		if got := render(name); got != want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, want)
		}
	}

	// The bound keeps the newest statusMax, the tail, and counts the rest.
	for name, c := range map[string]struct{ older, first, last, closed int }{
		"max":               {0, 1, statusMax, 0},
		"max_plus_1":        {1, 2, statusMax + 1, 0},
		"max_plus_5_closed": {5, 6, statusMax + 5, 2},
	} {
		got := render(name)
		lines := strings.Split(got, "\n")
		if lines[0] != "ここのスレッド:" {
			t.Fatalf("%s: heading %q", name, lines[0])
		}
		lines = lines[1:]
		if c.older > 0 {
			if want := "（古い " + strconv.Itoa(c.older) + " 件は省略）"; lines[0] != want {
				t.Fatalf("%s: older line %q, want %q", name, lines[0], want)
			}
			lines = lines[1:]
		} else if strings.Contains(got, "省略") {
			t.Fatalf("%s: nothing is omitted but %q", name, got)
		}
		if c.closed > 0 {
			if want := "ほかに終了済み " + strconv.Itoa(c.closed) + " 件。"; lines[len(lines)-1] != want {
				t.Fatalf("%s: closed line %q, want %q", name, lines[len(lines)-1], want)
			}
			lines = lines[:len(lines)-1]
		}
		if len(lines) != statusMax {
			t.Fatalf("%s: %d rows, want %d: %q", name, len(lines), statusMax, got)
		}
		if first, last := "#"+strconv.Itoa(c.first)+" 待機中: t", "#"+strconv.Itoa(c.last)+" 待機中: t"; lines[0] != first || lines[len(lines)-1] != last {
			t.Fatalf("%s: rows %q .. %q, want %q .. %q", name, lines[0], lines[len(lines)-1], first, last)
		}
	}
}

func TestRenderStatusRefusesAnUnsupportedLanguage(t *testing.T) {
	th := statusThreads()["bare"]
	for _, language := range []string{"", "fr", "EN"} {
		if got, err := renderThreadStatus(language, th); err == nil {
			t.Errorf("thread in %q: %q, no error", language, got)
		}
		if got, err := renderChannelStatus(language, []control.ThreadInfo{th}); err == nil {
			t.Errorf("channel in %q: %q, no error", language, got)
		}
	}
}
