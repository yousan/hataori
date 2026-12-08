package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

const (
	unavailableEN    = "The supervisor is unavailable; worker management is unavailable."
	availableAgainEN = "The supervisor is available again; worker management has resumed."
	unavailableJA    = "スーパーバイザーが利用できないため、ワーカー管理を利用できません。"
	availableAgainJA = "スーパーバイザーが再び利用可能になり、ワーカー管理が再開されました。"
)

// availabilityLines stores an outage without a detail, one with detail, and
// a recovery in a supervisor thread of channel, and returns what each posts.
func availabilityLines(t *testing.T, f *front, detail string) []string {
	t.Helper()
	id, _ := f.started(t)
	f.setKind(t, id, control.KindSupervisor)
	var got []string
	for i, tc := range []struct{ outcome, reason, detail string }{
		{"failure", "unavailable", ""},
		{"failure", "unavailable", detail},
		{"completion", "", ""},
	} {
		d := map[string]any{"turn": i + 1, "by": "caller", "outcome": tc.outcome, "background": 0}
		if tc.reason != "" {
			d["reason"] = tc.reason
		}
		if tc.detail != "" {
			d["detail"] = tc.detail
		}
		pos := f.event(t, id, "turn_ended", d)
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		ev := control.Event{Pos: pos, Thread: id, Scope: channel, Kind: "turn_ended", Data: raw}
		rows, err := f.fe.rowsFor(context.Background(), &reader{}, ev, []surface.Conversation{f.conv(id)})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("event %d: %d rows", i, len(rows))
		}
		got = append(got, rows[0].Message.Text)
	}
	return got
}

func TestSupervisorAvailabilityFollowsScopeLanguage(t *testing.T) {
	detail := "subscription rejected; check provider settings"
	english := []string{unavailableEN, unavailableEN + "\n" + detail, availableAgainEN}
	japanese := []string{unavailableJA, unavailableJA + "\n" + detail, availableAgainJA}
	cases := []struct {
		name string
		opt  func(*FrontEnd)
		want []string
	}{
		{"no language", func(*FrontEnd) {}, english},
		{"ja scope", func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"} }, japanese},
		{"ja elsewhere", func(fe *FrontEnd) { fe.Scopes["off"] = Scope{Language: "ja"} }, english},
		{"ja instance, en scope", func(fe *FrontEnd) {
			fe.Language = "ja"
			fe.Scopes[channel] = Scope{Enabled: true, Language: "en"}
		}, english},
		{"ja instance", func(fe *FrontEnd) { fe.Language = "ja" }, japanese},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := availabilityLines(t, newFront(t, workspaces{}, tc.opt), detail)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The provider's detail is opaque: it is inserted once, as it is, and the
// front end neither cuts nor extends it, in either language.
func TestSupervisorAvailabilityDetailIsVerbatim(t *testing.T) {
	detail := strings.Repeat("あ", maxDetail+500) + "\n{{.detail}} {{if .x}}`approve`{{end}} %s\n"
	for _, tc := range []struct {
		language, head string
	}{{"", unavailableEN}, {"ja", unavailableJA}} {
		t.Run("language "+tc.language, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: tc.language} })
			got := availabilityLines(t, f, detail)
			if want := tc.head + "\n" + detail; got[1] != want {
				t.Fatalf("got %d bytes, want %d bytes", len(got[1]), len(want))
			}
		})
	}
}
