package report

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestReportSummaryOptInAndScrub(t *testing.T) {
	st := reportStore(t)
	ctx := context.Background()
	appendText := func(id control.ThreadID, text string) {
		b, _ := json.Marshal(map[string]any{"session": 1, "text": text, "final": true})
		if err := st.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.Append(ctx, control.Event{Thread: id, Kind: "text", Time: time.Now(), Data: b})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendText(1, "earlier-context")
	if _, err := st.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope-marker','',1,1,'answer','{"text":"retry-answer-context"}')`); err != nil {
		t.Fatal(err)
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed", "detail": "never-read-detail"})
	appendText(1, "after-failure-excluded")
	calls := 0
	identity := func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent"} }
	if _, _, err := Load(ctx, st.DB, 1, identity, testIssueURL); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("plain draft ran an agent")
	}
	secrets := []string{"/fixture/private/file", "https://fixture.invalid/private", "person@fixture.invalid", "192.0.2.4", "123456789012345678", "fixture_secret_abcdefghijklmnopqrstuvwxyz"}
	d, err := Summarize(ctx, st.DB, 1, pos, identity, testIssueURL, func(_ context.Context, name, scope, prompt string) (string, error) {
		calls++
		if name != "test-agent" || scope != "scope-marker" || !strings.Contains(prompt, "earlier-context") || !strings.Contains(prompt, "retry-answer-context") || strings.Contains(prompt, "after-failure-excluded") || strings.Contains(prompt, "never-read-detail") {
			t.Fatalf("wrong context: %s", prompt)
		}
		return strings.Join(secrets, " "), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !strings.Contains(d.Markdown, "Optional agent summary") {
		t.Fatalf("calls=%d draft=%s", calls, d.Markdown)
	}
	for _, s := range secrets {
		if strings.Contains(d.Markdown, s) || strings.Contains(d.URL, s) {
			t.Fatalf("leaked %q", s)
		}
	}
	var state string
	st.DB.QueryRow(`SELECT state FROM threads WHERE id=1`).Scan(&state)
	if state != "failed" {
		t.Fatalf("changed failed thread: %s", state)
	}
}

func TestReportSummaryLongOutputMarked(t *testing.T) {
	d := WithSummary(Draft{Title: "test"}, strings.Repeat("字", 601), testIssueURL)
	s := strings.Split(d.Markdown, "```text\n")[1]
	s = strings.Split(s, "\n```")[0]
	if utf8.RuneCountInString(s) > SummaryLimit || !strings.Contains(s, "<truncated>") {
		t.Fatalf("summary=%q", s)
	}
	d = WithSummary(Draft{}, strings.Repeat("字", 600), nil)
	if strings.Contains(d.Markdown, "<truncated>") {
		t.Fatal("600 characters were marked as oversized")
	}
}

// The summary the issue describes: prose with no sensitive syntax must reach
// the owner readable, not as <redacted>.
func TestReportSummaryKeepsProse(t *testing.T) {
	prose := "The agent was starting a new session for a build task. The CLI exited during startup because the login had expired; no retries were attempted."
	d := WithSummary(Draft{Title: "test"}, prose, testIssueURL)
	if !strings.Contains(d.Markdown, "```text\n"+prose+"\n```") {
		t.Fatalf("prose was not kept: %s", d.Markdown)
	}
	if strings.Contains(d.Markdown, "<redacted>") {
		t.Fatalf("redacted prose: %s", d.Markdown)
	}
}

func TestScrubSummaryRemovesSyntaxKeepsWords(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Failed while reading /home/alice/project/main.go and then retried.", "Failed while reading <path> and then retried."},
		{"It fetched https://private.example/a?q=1 twice.", "It fetched <url> twice."},
		{"The reply went to alice@example.org by mistake.", "The reply went to <email> by mistake."},
		{"Connect to 192.0.2.4 timed out after 30 seconds.", "Connect to <ip> timed out after 30 seconds."},
		{"Thread 123456789012345678 was resumed.", "Thread <id> was resumed."},
		{"Token fixture_secret_abcdefghijklmnopqrstuvwxyz was rejected.", "Token <token> was rejected."},
		{"Lookup of build.internal.example failed.", "Lookup of <host> failed."},
		{"Edited src/main.go and foo/bar/baz.go.", "Edited <path> and <path>"},
		{"Card 4111 1111 1111 1111 and 1,234,567,890,123,456 appeared.", "Card <id> and <id> appeared."},
		{"Set API_KEY=shortsecret first.", "Set <assignment> first."},
		{"Opened %2Fhome%2Falice and \\u002fhome\\u002falice.", "Opened <encoded> and <encoded>"},
		{"\x1b[31mred\x1b[0m\n\n  two\tlines​", "[31mred[0m two lines"},
		{"", "<empty>"},
	} {
		if got := ScrubSummary(tc.in); got != tc.want {
			t.Errorf("ScrubSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestScrubSummaryRemovesRelativeBackslashPaths(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`Edited a\b and src\main.go.`, "Edited <path> and <path>"},
		{`Edited Users\alice\Documents\acme-secret-plan today.`, "Edited <path> today."},
		{`Checked .\clients\acme\contract and ..\alice\notes`, "Checked <path> and <path>"},
		{`Opened ..\a, then "dir\file" again.`, `Opened <path> then "<path>" again.`},
		{`Read C:\Users\alice\x and \\server\share\y.`, "Read <path> and <path>"},
	} {
		got := ScrubSummary(tc.in)
		if got != tc.want {
			t.Errorf("ScrubSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if strings.Contains(got, `\`) {
			t.Errorf("ScrubSummary(%q) kept a backslash: %q", tc.in, got)
		}
	}
}

// An apostrophe inside a file name, usually from a person's name, does not end
// the path: nothing of the segment after it is left.
func TestScrubSummaryPathWithApostrophe(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`..\clients\o'brien`, "<path>"},
		{`.\notes\d'angelo-contract`, "<path>"},
		{`src/o'brien`, "<path>"},
		{`Edited ..\clients\o'brien and failed`, "Edited <path> and failed"},
		{`Opened /home/o'brien/notes today.`, "Opened <path> today."},
		{`Opened O'Brien/notes and D'Angelo\plan.`, "Opened <path> and <path>"},
		{`Saved clients\o'brien\d'angelo\x twice`, "Saved <path> twice"},
		{`Read 'src/o'brien' and "..\o'brien" again.`, `Read '<path>' and "<path>" again.`},
		{`it's fine`, "it's fine"},
		{`It's the user's call, isn't it?`, "It's the user's call, isn't it?"},
	} {
		got := ScrubSummary(tc.in)
		if got != tc.want {
			t.Errorf("ScrubSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if strings.Contains(strings.ToLower(got), "brien") || strings.Contains(strings.ToLower(got), "angelo") {
			t.Errorf("ScrubSummary(%q) kept part of a path: %q", tc.in, got)
		}
	}
}

func TestScrubSummaryRemovesNonASCIIHosts(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Connected to café.example and münchen.de then bücher.acme.io", "Connected to <host> and <host> then <host>"},
		{"Lookup of xn--test.example.café failed.", "Lookup of <host> failed."},
		{"Resolved 例え.テスト and api.例え.jp.", "Resolved <host> and <host>."},
		{"Resolved cafe\u0301.example today.", "Resolved <host> today."},
		{"Set HOST=münchen.de first.", "Set <assignment> first."},
		{"A naïve café served crème brûlée.", "A naïve café served crème brûlée."},
		{"Lookup of москва2.example failed.", "Lookup of <host> failed."},
		{"サーバーmünchen.deに接続できませんでした", "<host>に接続できませんでした"},
		{"Lookup of القاهرة2.example failed.", "Lookup of <host> failed."},
		{"Lookup of שלום2.example failed.", "Lookup of <host> failed."},
		{"Lookup of मुंबई2.example and हिंदीab.example failed.", "Lookup of <host> and <host> failed."},
		{"Lookup of հայ2.example and თბილისი2.example failed.", "Lookup of <host> and <host> failed."},
		{"Resolved 例え2.jp, 例えapi.jp and 東京2.example.com.", "Resolved <host>, <host> and <host>."},
		{"Resolved 서울2.kr and ไทย2.example (例え-api.example).", "Resolved <host> and <host> (<host>)."},
		{"接続先：例え2.jp", "接続先：<host>"},
		// A label that starts in an unspaced script leaves no part, whatever
		// follows it.
		{"接続先は例え2.jp。例え2.jp、例え2.jp！例え2.jp？例え2.jp，例え2.jp：", "<host>。<host>、<host>！<host>？<host>，<host>："},
		{"接続先は例えapi.jpです", "<host>です"},
		{"서울2.kr에 연결", "<host>에 연결"},
		{"ไทย2.exampleล้มเหลว", "<host>ล้มเหลว"},
		{"api.例えtest.jp に接続", "<host> に接続"},
		{"Lookup of münchen例え2.jp and Ｍü例え2.jp failed.", "Lookup of <host> and <host> failed."},
		{"Resolved cafe例え2.jp, ab-例え2.jp and 例えmü東京2.de.", "Resolved <host>, <host> and <host>."},
		{"api例え2.jpです", "<host>です"},
		{"例え2.jp/a/b と 例え2.jp（本番）・東京2.example.com…", "<host><path> と <host>（本番）・<host>…"},
	} {
		if got := ScrubSummary(tc.in); got != tc.want {
			t.Errorf("ScrubSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// In scripts written without spaces, the prose after a scrubbed host, version
// or file name is kept. The unspaced text written directly before one cannot be
// told from a label and goes with it.
func TestScrubSummaryKeepsUnspacedProseAfterHosts(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"example.comに接続できませんでした", "<host>に接続できませんでした"},
		{"サーバーexample.comに接続できませんでした。再試行します", "<host>に接続できませんでした。再試行します"},
		{"v1.2.3で修正されました", "<host>で修正されました"},
		{"file.txtを開けません、権限がありません", "<host>を開けません、権限がありません"},
		{"连接example.com失败", "<host>失败"},
		{"原因: 接続先はexample.com。再試行します", "原因: <host>。再試行します"},
		{"example.com에 연결할 수 없습니다", "<host>에 연결할 수 없습니다"},
	} {
		if got := ScrubSummary(tc.in); got != tc.want {
			t.Errorf("ScrubSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestScrubSummaryStaysInTextBlock(t *testing.T) {
	got := ScrubSummary("done\n```\n# heading\n[x](y)\n````")
	if strings.ContainsAny(got, "`\n") {
		t.Fatalf("can leave the text block: %q", got)
	}
	d := WithSummary(Draft{}, "done\n```\n# injected", nil)
	if strings.Count(d.Markdown, "```") != 2 {
		t.Fatalf("fence count changed: %q", d.Markdown)
	}
}

func TestScrubSummaryBoundsInputWithoutPartialToken(t *testing.T) {
	// A token cut by the input bound must not survive as a recognizable prefix.
	in := strings.Repeat("word ", summaryInputLimit/5-2) + "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	got := ScrubSummary(in)
	if strings.Contains(got, "AbCd") {
		t.Fatalf("token prefix survived: %q", got[len(got)-40:])
	}
}
