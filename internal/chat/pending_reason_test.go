package chat

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire/golden"
)

// pendingReasonFixtures reads the pending reasons' inventory sources and
// their bilingual examples.
func pendingReasonFixtures(t *testing.T) (sources []struct {
	ID, Code, Path, Literal string
	Facts                   []struct{ EN, JA string }
}, en, ja map[string]string) {
	t.Helper()
	var inv struct {
		Sources []struct {
			ID      string `json:"id"`
			Code    string `json:"code"`
			Path    string `json:"path"`
			Literal string `json:"literal"`
			Facts   []struct {
				EN string `json:"en"`
				JA string `json:"ja"`
			} `json:"facts"`
		} `json:"sources"`
	}
	var examples []struct {
		ID string `json:"id"`
		EN string `json:"en"`
		JA string `json:"ja"`
	}
	for path, out := range map[string]any{
		"textcatalog/testdata/pendingreason/inventory.json": &inv,
		"textcatalog/testdata/pendingreason/examples.json":  &examples,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	en, ja = map[string]string{}, map[string]string{}
	for _, ex := range examples {
		en[ex.ID], ja[ex.ID] = ex.EN, ex.JA
	}
	for _, s := range inv.Sources {
		sources = append(sources, struct {
			ID, Code, Path, Literal string
			Facts                   []struct{ EN, JA string }
		}{s.ID, s.Code, s.Path, s.Literal, nil})
		for _, f := range s.Facts {
			sources[len(sources)-1].Facts = append(sources[len(sources)-1].Facts, struct{ EN, JA string }{f.EN, f.JA})
		}
	}
	if len(sources) == 0 || len(sources) != len(pendingReasonIDs) {
		t.Fatalf("the inventory lists %d codes, the chat maps %d", len(sources), len(pendingReasonIDs))
	}
	return sources, en, ja
}

// Every known code renders, with no language and in English, its producer's
// words byte for byte as the core writes them today, and in Japanese its
// recorded translation, which keeps every fact of the English.
func TestPendingReasonTextKnownCodes(t *testing.T) {
	sources, en, ja := pendingReasonFixtures(t)
	for _, s := range sources {
		code := pendingReason(s.Code)
		if pendingReasonIDs[code] != s.ID {
			t.Fatalf("%s: code %q maps to %q", s.ID, s.Code, pendingReasonIDs[code])
		}
		src, err := os.ReadFile(filepath.Join("..", "..", s.Path))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(src), strconv.Quote(s.Literal)) != 1 || en[s.ID] != s.Literal {
			t.Fatalf("%s: the producer's words in %s differ from the example", s.ID, s.Path)
		}
		for _, language := range []string{"", "en"} {
			if got, err := pendingReasonText(code, language); err != nil || got != s.Literal {
				t.Errorf("%s, language %q:\n got %q, %v\nwant %q", s.Code, language, got, err, s.Literal)
			}
		}
		got, err := pendingReasonText(code, "ja")
		if err != nil || got != ja[s.ID] {
			t.Errorf("%s, ja:\n got %q, %v\nwant %q", s.Code, got, err, ja[s.ID])
		}
		for _, f := range s.Facts {
			if !strings.Contains(got, f.JA) {
				t.Errorf("%s, ja: lost %q", s.Code, f.JA)
			}
		}
	}
}

// The machine-unavailable notice says, in both languages, both that accepted
// actions wait for reconciliation and that a pending stop has stopped
// nothing. The fragments are fixed here, not read from the inventory, so
// dropping the stop qualification from the catalog fails this test.
func TestPendingReasonTextMachineUnavailable(t *testing.T) {
	for language, facts := range map[string][]string{
		"en": {"The machine is unavailable", "accepted actions wait for reconciliation", "No pending stop has stopped anything."},
		"ja": {"マシンを利用できません", "受け付けた操作は、状態の照合が済むまで待機します", "保留中の停止は、まだ何も停止していません"},
	} {
		got, err := pendingReasonText(pendingMachineUnavailable, language)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range facts {
			if !strings.Contains(got, f) {
				t.Errorf("%s: %q lost %q", language, got, f)
			}
		}
	}
	const before = "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."
	if got, _ := pendingReasonText(pendingMachineUnavailable, ""); got != before {
		t.Errorf("English changed:\n got %q\nwant %q", got, before)
	}
}

// A code this version does not know renders the bounded generic notice in
// either language: never the code, never English words given as a code, and
// no claim that anything stopped or completed. A language other than en or
// ja is an error.
func TestPendingReasonTextUnknownCode(t *testing.T) {
	const words = "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."
	for _, code := range []pendingReason{
		"",
		"a_code_from_a_newer_daemon",
		"MACHINE_UNAVAILABLE",
		"machine_unavailable ",
		words,
		pendingReason(strings.Repeat("stopped ", 1000)),
		"{{.reason}}",
	} {
		for language, want := range map[string]string{
			"":   "An accepted machine action is waiting.",
			"en": "An accepted machine action is waiting.",
			"ja": "受け付けたマシン操作は待機しています。",
		} {
			got, err := pendingReasonText(code, language)
			if err != nil || got != want {
				t.Errorf("code %.40q, language %q: %q, %v; want %q", code, language, got, err, want)
			}
			if code != "" && strings.Contains(got, string(code)) {
				t.Errorf("code %.40q shown", code)
			}
		}
	}
	for _, language := range []string{"fr", "EN", " ja"} {
		if got, err := pendingReasonText(pendingMachineUnavailable, language); err == nil {
			t.Errorf("language %q accepted: %q", language, got)
		}
	}
}

// The runtime selects the thread's scope language, with instance fallback.
// Coded events use the catalog even when their opaque prose differs.
func TestPendingNoticeFollowsScopeLanguage(t *testing.T) {
	const en = "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."
	const ja = "マシンを利用できません。受け付けた操作は、状態の照合が済むまで待機します。保留中の停止は、まだ何も停止していません。"
	f := &FrontEnd{Scopes: map[string]Scope{
		"japanese": {Enabled: true, Language: "ja"},
		"english":  {Enabled: true, Language: "en"},
		"default":  {Enabled: true},
	}}
	for _, prose := range []string{en, "opaque producer text"} {
		data := fmt.Sprintf(`{"action":"held","state":"pending","reason":%q,"reason_code":"machine_unavailable"}`, prose)
		for _, instance := range []string{"", "en", "ja"} {
			f.Language = instance
			for scope, want := range map[string]string{"japanese": ja, "english": en, "default": en} {
				if scope == "default" && instance == "ja" {
					want = ja
				}
				if got := heldRefusedRow(t, f, scope, data); got != want {
					t.Errorf("instance %q, scope %q: got %q, want %q", instance, scope, got, want)
				}
			}
		}
	}
}

// A real historical wire golden is replayed without a code. Both its opaque
// prose and the later machine-unavailable prose remain byte-identical.
func TestPendingNoticeLegacyReplay(t *testing.T) {
	const words = "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."
	messages, err := golden.Read("../wire/testdata/protocol/3.47.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var historical struct{ Event control.Event }
	if err := json.Unmarshal(messages["event-machine_action.json"], &historical); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*FrontEnd{
		{Scopes: map[string]Scope{channel: {Enabled: true}}},
		{Language: "ja", Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}}},
	} {
		for data, want := range map[string]string{
			string(historical.Event.Data):                                            "No stop has been performed; waiting for reconciliation.",
			fmt.Sprintf(`{"action":"held","state":"pending","reason":%q}`, words):    words,
			`{"action":"held","state":"pending","reason":"opaque","reason_code":""}`: "opaque",
		} {
			if got := heldRefusedRow(t, f, channel, data); got != want {
				t.Errorf("legacy notice changed: got %q, want %q", got, want)
			}
		}
	}
}

func TestPendingNoticeUnknownCode(t *testing.T) {
	for language, want := range map[string]string{
		"en": "An accepted machine action is waiting.",
		"ja": "受け付けたマシン操作は待機しています。",
	} {
		f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: language}}}
		for _, code := range []string{"new_code", "not_open", "pendingreason.machine_unavailable", "machine_unavailable ", strings.Repeat("stopped ", 1000)} {
			data := fmt.Sprintf(`{"action":"held","state":"pending","reason":"The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything.","reason_code":%q}`, code)
			if got := heldRefusedRow(t, f, channel, data); got != want {
				t.Errorf("%s, code %.40q: got %q, want %q", language, code, got, want)
			}
		}
	}
}

// The formatter brings no translation into the core or the runner, and
// depends on neither.
func TestPendingReasonNoCoreDependency(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "pending_reason.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if strings.Contains(path, "/internal/") && path != "github.com/yousan/hataori/internal/chat/textcatalog" {
			t.Errorf("pending_reason.go imports %s", path)
		}
	}
	for _, dir := range []string{"../core", "../runner"} {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(names) == 0 {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, name := range names {
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				if path, _ := strconv.Unquote(imp.Path.Value); strings.HasPrefix(path, "github.com/yousan/hataori/internal/chat") {
					t.Errorf("%s imports %s", name, path)
				}
			}
		}
	}
}
