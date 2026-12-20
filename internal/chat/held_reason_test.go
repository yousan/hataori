package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// heldRefusedRow posts a machine_action event of scope as the events reader
// does and returns its one line.
func heldRefusedRow(t *testing.T, f *FrontEnd, scope, data string) string {
	t.Helper()
	ev := control.Event{Pos: 7, Thread: 1, Scope: scope, Kind: "machine_action", Data: json.RawMessage(data)}
	rows, err := f.rowsFor(context.Background(), &reader{}, ev, []surface.Conversation{{Channel: scope, Thread: "t1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%s: %d rows", data, len(rows))
	}
	return rows[0].Message.Text
}

// heldExamples reads the inventory rows of the coded refusal producers,
// heldRefusalReason and queuedRefusalReason, and the examples of their
// entries.
func heldExamples(t *testing.T) (codes map[string]string, en, ja map[string]string) {
	t.Helper()
	var inv struct {
		Sources []struct {
			ID     string `json:"id"`
			Code   string `json:"code"`
			Symbol string `json:"symbol"`
		} `json:"sources"`
	}
	var examples []struct {
		ID     string `json:"id"`
		EN     string `json:"en"`
		JA     string `json:"ja"`
		Nested any    `json:"nested"`
	}
	for path, out := range map[string]any{
		"textcatalog/testdata/actionreason/source-inventory.json": &inv,
		"textcatalog/testdata/actionreason/examples.json":         &examples,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	codes, en, ja = map[string]string{}, map[string]string{}, map[string]string{}
	for _, ex := range examples {
		if ex.Nested == nil {
			en[ex.ID], ja[ex.ID] = ex.EN, ex.JA
		}
	}
	for _, s := range inv.Sources {
		if s.Symbol == "heldRefusalReason" || s.Symbol == "queuedRefusalReason" {
			if s.Code == "" || en[s.ID] == "" {
				t.Fatalf("%s: no code or no example", s.ID)
			}
			codes[s.Code] = s.ID
		}
	}
	if len(codes) != len(heldReasonIDs) {
		t.Fatalf("the inventory lists %d codes, the chat maps %d", len(codes), len(heldReasonIDs))
	}
	return codes, en, ja
}

// With no language set anywhere, every refusal is posted byte for byte as
// before codes: the coded ones of every heldRefusalReason branch, and the
// ones without a code, whose producer's words are kept.
func TestHeldRefusedNoticeEnglishUnchanged(t *testing.T) {
	codes, en, _ := heldExamples(t)
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	type row struct{ name, data, want string }
	var table []row
	for code, id := range codes {
		for _, action := range []string{"send", "answer", "stop", "pending input", "initial input"} {
			// The event as the core writes it: its English words and the code.
			table = append(table, row{code + " " + action,
				fmt.Sprintf(`{"action":%q,"state":"refused","reason":%q,"reason_code":%q}`, action, en[id], code),
				"Queued machine action refused: " + en[id]})
			// Stored before codes.
			table = append(table, row{code + " " + action + " without code",
				fmt.Sprintf(`{"action":%q,"state":"refused","reason":%q}`, action, en[id]),
				"Queued machine action refused: " + en[id]})
		}
	}
	for _, r := range []struct{ action, reason string }{
		{"initial input", "authorization or scope changed; initial delivery was withdrawn"},
		{"pending input", "authorization or scope changed; queued delivery was withdrawn"},
		{"answer", "the original request no longer accepts this answer; no replacement request was answered"},
		{"answer", ""},
	} {
		data, _ := json.Marshal(map[string]string{"action": r.action, "state": "refused", "reason": r.reason})
		table = append(table, row{"uncoded " + r.action + " " + r.reason, string(data), "Queued machine action refused: " + r.reason})
	}
	for _, r := range table {
		if got := heldRefusedRow(t, f, channel, r.data); got != r.want {
			t.Errorf("%s:\n got %q\nwant %q", r.name, got, r.want)
		}
		if got := heldRefusedRow(t, &FrontEnd{Language: "en", Scopes: map[string]Scope{channel: {Enabled: true, Language: "en"}}}, channel, r.data); got != r.want {
			t.Errorf("%s, en: got %q", r.name, got)
		}
	}
}

// A refusal is posted in the language of its thread's scope: in Japanese in
// a thread of a scope set to ja, in English in a thread of a scope with no
// language, on the same instance. The words come from the code, not from the
// stored English.
func TestHeldRefusedNoticeFollowsScopeLanguage(t *testing.T) {
	codes, en, ja := heldExamples(t)
	const other = "C_other"
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, other: {Enabled: true}}}
	for code, id := range codes {
		data := fmt.Sprintf(`{"action":"send","state":"refused","reason":"something else","reason_code":%q}`, code)
		if got, want := heldRefusedRow(t, f, channel, data), "キューに入っていたマシン操作は拒否されました: "+ja[id]; got != want {
			t.Errorf("%s, ja scope:\n got %q\nwant %q", code, got, want)
		}
		if got, want := heldRefusedRow(t, f, other, data), "Queued machine action refused: "+en[id]; got != want {
			t.Errorf("%s, unset scope:\n got %q\nwant %q", code, got, want)
		}
	}
	// The instance's language applies to a scope that sets none.
	f = &FrontEnd{Language: "ja", Scopes: map[string]Scope{channel: {Enabled: true, Language: "en"}, other: {Enabled: true}}}
	data := `{"action":"stop","state":"refused","reason":"the original request is no longer open","reason_code":"not_open"}`
	if got := heldRefusedRow(t, f, channel, data); got != "Queued machine action refused: the original request is no longer open" {
		t.Errorf("en scope on a ja instance: %q", got)
	}
	if got := heldRefusedRow(t, f, other, data); got != "キューに入っていたマシン操作は拒否されました: 元のリクエストはすでに終了しています" {
		t.Errorf("unset scope on a ja instance: %q", got)
	}
}

// A refusal with a code the chat does not know shows the bounded generic
// reason in the thread's language, never the stored English, translated or
// not. A refusal without a code keeps its producer's words unchanged inside
// the line, untranslated.
func TestHeldRefusedNoticeUnknownOrMissingCode(t *testing.T) {
	en := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	ja := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}}}
	for name, data := range map[string]string{
		"unknown code":       `{"action":"send","state":"refused","reason":"the original request is no longer open","reason_code":"request_gone"}`,
		"catalog id as code": `{"action":"send","state":"refused","reason":"the original request is no longer open","reason_code":"actionreason.held.not_open"}`,
		"proposal code":      `{"action":"send","state":"refused","reason":"not allowed","reason_code":"not_allowed"}`,
		"unknown, no words":  `{"action":"send","state":"refused","reason":"","reason_code":"request_gone"}`,
	} {
		if got, want := heldRefusedRow(t, en, channel, data), "Queued machine action refused: the queued action was refused"; got != want {
			t.Errorf("%s, en:\n got %q\nwant %q", name, got, want)
		}
		if got, want := heldRefusedRow(t, ja, channel, data), "キューに入っていたマシン操作は拒否されました: キューに入っていた操作は拒否されました"; got != want {
			t.Errorf("%s, ja:\n got %q\nwant %q", name, got, want)
		}
	}
	for name, tc := range map[string]struct{ data, reason string }{
		"stored before codes":         {`{"action":"answer","state":"refused","reason":"the original request is no longer open"}`, "the original request is no longer open"},
		"runner refusal before codes": {`{"action":"pending input","state":"refused","reason":"authorization or scope changed; queued delivery was withdrawn"}`, "authorization or scope changed; queued delivery was withdrawn"},
		"empty code":                  {`{"action":"stop","state":"refused","reason":"the original turn ended","reason_code":""}`, "the original turn ended"},
	} {
		if got, want := heldRefusedRow(t, ja, channel, tc.data), "キューに入っていたマシン操作は拒否されました: "+tc.reason; got != want {
			t.Errorf("%s, ja:\n got %q\nwant %q", name, got, want)
		}
	}
	// A pending notice and a dispatched action are unchanged.
	if got := heldRefusedRow(t, ja, channel, `{"action":"held","state":"pending","reason":"The machine is unavailable."}`); got != "The machine is unavailable." {
		t.Errorf("pending: %q", got)
	}
	rows, err := ja.rowsFor(context.Background(), &reader{}, control.Event{Pos: 7, Thread: 1, Scope: channel, Kind: "machine_action",
		Data: json.RawMessage(`{"action":"send","state":"dispatched","reason":""}`)}, []surface.Conversation{{Channel: channel, Thread: "t1"}})
	if err != nil || len(rows) != 0 {
		t.Errorf("dispatched: %v %v", rows, err)
	}
}

// The refusals of queued input that the runner and the core's initial-input
// revalidation write, as they write them since 4.23: in a ja scope the line
// carries the Japanese reason; in another scope of the same instance, with no
// language set, it stays byte for byte as before codes.
func TestQueuedRefusalNoticeFollowsScopeLanguage(t *testing.T) {
	const other = "C_other"
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, other: {Enabled: true}}}
	for _, tc := range []struct{ action, code, en, ja string }{
		{"answer", "answer_not_accepted", "the original request no longer accepts this answer; no replacement request was answered",
			"元のリクエストはこの回答をもう受け付けません。代わりのリクエストにも回答していません"},
		{"answer", "answer_withdrawn", "authorization or scope changed; queued answer was withdrawn",
			"権限またはスコープが変わったため、キューに入っていた回答を取り下げました"},
		{"pending input", "pending_withdrawn", "authorization or scope changed; queued delivery was withdrawn",
			"権限またはスコープが変わったため、キューに入っていた入力の配信を取り下げました"},
		{"initial input", "initial_withdrawn", "authorization or scope changed; initial delivery was withdrawn",
			"権限またはスコープが変わったため、最初の入力の配信を取り下げました"},
	} {
		coded, _ := json.Marshal(map[string]string{"action": tc.action, "state": "refused", "reason": tc.en, "reason_code": tc.code})
		uncoded, _ := json.Marshal(map[string]string{"action": tc.action, "state": "refused", "reason": tc.en})
		if got, want := heldRefusedRow(t, f, channel, string(coded)), "キューに入っていたマシン操作は拒否されました: "+tc.ja; got != want {
			t.Errorf("%s, ja scope:\n got %q\nwant %q", tc.code, got, want)
		}
		before := heldRefusedRow(t, f, other, string(uncoded))
		if got := heldRefusedRow(t, f, other, string(coded)); got != before || got != "Queued machine action refused: "+tc.en {
			t.Errorf("%s, unset scope:\n got %q\nbefore codes %q", tc.code, got, before)
		}
		// An older event without the code keeps its English words in a ja scope.
		if got, want := heldRefusedRow(t, f, channel, string(uncoded)), "キューに入っていたマシン操作は拒否されました: "+tc.en; got != want {
			t.Errorf("%s without code, ja scope:\n got %q\nwant %q", tc.code, got, want)
		}
	}
}
