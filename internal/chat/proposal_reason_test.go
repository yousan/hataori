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

// proposalAnswered decodes a proposal_answered event's data as rowsFor does.
func proposalAnswered(t *testing.T, data string) eventData {
	t.Helper()
	var d eventData
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// For every code the inventory lists for an approved proposal that failed,
// the posted line is rendered from the catalog: in English byte for byte the
// line posted before codes, from the producer's words, and in Japanese the
// catalog's reason.
func TestProposalDoneRendersReasonCodes(t *testing.T) {
	var inv struct {
		Sources []struct {
			ID     string `json:"id"`
			Code   string `json:"code"`
			Symbol string `json:"symbol"`
		} `json:"sources"`
	}
	var examples []struct {
		ID     string            `json:"id"`
		Values map[string]string `json:"values"`
		EN     string            `json:"en"`
		JA     string            `json:"ja"`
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
	coded := 0
	for _, s := range inv.Sources {
		if s.Symbol != "proposalOutcome" {
			continue
		}
		coded++
		var ex *struct {
			ID     string            `json:"id"`
			Values map[string]string `json:"values"`
			EN     string            `json:"en"`
			JA     string            `json:"ja"`
		}
		for i := range examples {
			if examples[i].ID == s.ID {
				ex = &examples[i]
			}
		}
		if s.Code == "" || ex == nil {
			t.Fatalf("%s: no code or no example", s.ID)
		}
		params, _ := json.Marshal(ex.Values)
		for _, action := range []string{"send", "start"} {
			not := map[string]string{"send": "was not sent", "start": "was not started"}[action]
			// The event as the core writes it: its English words, the code
			// and the parameters.
			d := proposalAnswered(t, fmt.Sprintf(`{"request":"proposal-1","number":3,"action":%q,"allow":true,"outcome":"failed","principal":"alice","reason":%q,"reason_code":%q,"reason_params":%s}`,
				action, ex.EN, s.Code, params))
			before := fmt.Sprintf("Approved by %s, but proposal %d %s: %s.", "alice", 3, not, ex.EN)
			if got := (&FrontEnd{}).proposalDone("", d); got != before {
				t.Errorf("%s %s, English:\n got %q\nwant %q", s.Code, action, got, before)
			}
			if got := (&FrontEnd{Language: "en"}).proposalDone("", d); got != before {
				t.Errorf("%s %s, en: got %q", s.Code, action, got)
			}
			want := fmt.Sprintf("Approved by %s, but proposal %d %s: %s.", "alice", 3, not, ex.JA)
			if got := (&FrontEnd{Language: "ja"}).proposalDone("", d); got != want {
				t.Errorf("%s %s, Japanese:\n got %q\nwant %q", s.Code, action, got, want)
			}
			// The words come from the code, not from the stored English.
			d.Reason = "something else"
			if got := (&FrontEnd{}).proposalDone("", d); got != before {
				t.Errorf("%s %s: the stored English was shown: %q", s.Code, action, got)
			}
		}
	}
	if coded != len(proposalReasonIDs) {
		t.Fatalf("the inventory lists %d codes, the chat maps %d", coded, len(proposalReasonIDs))
	}
}

// A failed proposal whose reason has no code, as one stored before codes, an
// unknown code, as one from a newer daemon, or a code without its
// parameters, shows the generic reason in the thread's language. The stored
// English is never shown translated or passed through.
func TestProposalDoneUnknownReasonCode(t *testing.T) {
	for name, data := range map[string]string{
		"stored before codes": `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed"}`,
		"no reason at all":    `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice"}`,
		"unknown code":        `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed","reason_code":"not_allowed_any_more"}`,
		"catalog id as code":  `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed","reason_code":"actionreason.proposal.not_allowed"}`,
		"missing parameters":  `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"the plugin guard stopped it at before_agent_run","reason_code":"plugin_stopped"}`,
		"extra parameters":    `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed","reason_code":"not_allowed","reason_params":{"plugin":"guard"}}`,
	} {
		d := proposalAnswered(t, data)
		for language, want := range map[string]string{
			"":   "Approved by alice, but proposal 3 was not sent: the call was refused.",
			"en": "Approved by alice, but proposal 3 was not sent: the call was refused.",
			"ja": "Approved by alice, but proposal 3 was not sent: 呼び出しは拒否されました.",
		} {
			if got := (&FrontEnd{Language: language}).proposalDone("", d); got != want {
				t.Errorf("%s, %q:\n got %q\nwant %q", name, language, got, want)
			}
		}
	}
	// The outcomes that carry no reason are unchanged.
	for data, want := range map[string]string{
		`{"number":3,"action":"send","allow":true,"outcome":"run","principal":"alice","target":8}`:    "Approved by alice: proposal 3 was sent to thread 8.",
		`{"number":3,"action":"start","allow":false,"outcome":"refused","principal":"alice"}`:         "Refused by alice: proposal 3 was not started.",
		`{"number":3,"action":"send","allow":true,"outcome":"closed","principal":"alice","target":8}`: "Approved by alice, but thread 8 is closed: proposal 3 was not sent.",
	} {
		if got := (&FrontEnd{Language: "ja"}).proposalDone("", proposalAnswered(t, data)); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The line that says an approved proposal failed is shared in the thread of
// its scope, so its reason follows the scope's language, not only the
// instance's, as the reopen refusal in the same thread does.
func TestProposalDoneFollowsScopeLanguage(t *testing.T) {
	const (
		coded   = `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed","reason_code":"not_allowed"}`
		uncoded = `{"request":"proposal-1","number":3,"action":"send","allow":true,"outcome":"failed","principal":"alice","reason":"not allowed"}`
	)
	for _, tc := range []struct {
		name, instance, scope string
		data, want            string
	}{
		{"scope ja, instance unset", "", "ja", coded, "Approved by alice, but proposal 3 was not sent: 許可されていません."},
		{"scope ja, instance unset, no code", "", "ja", uncoded, "Approved by alice, but proposal 3 was not sent: 呼び出しは拒否されました."},
		{"scope en, instance ja", "ja", "en", coded, "Approved by alice, but proposal 3 was not sent: not allowed."},
		{"scope en, instance ja, no code", "ja", "en", uncoded, "Approved by alice, but proposal 3 was not sent: the call was refused."},
		{"scope unset, instance ja", "ja", "", coded, "Approved by alice, but proposal 3 was not sent: 許可されていません."},
		{"nothing set", "", "", coded, "Approved by alice, but proposal 3 was not sent: not allowed."},
	} {
		f := &FrontEnd{Language: tc.instance, Scopes: map[string]Scope{channel: {Enabled: true, Language: tc.scope}}}
		// Posted as the events reader posts it: the scope is the event's.
		ev := control.Event{Pos: 7, Thread: 1, Scope: channel, Kind: "proposal_answered", Data: json.RawMessage(tc.data)}
		rows, err := f.rowsFor(context.Background(), &reader{}, ev, []surface.Conversation{{Channel: channel, Thread: "t1"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("%s: %d rows", tc.name, len(rows))
		}
		if got := rows[0].Message.Text; got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}
