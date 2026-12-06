package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

type invisibleCase struct {
	Session, Case, Text, Pasted, After string
	FirstPrompts                       []string          `json:"first_prompts"`
	Confirmed                          bool              `json:"confirmed"`
	Prompts                            []string          `json:"prompts"`
	Reports                            []json.RawMessage `json:"reports"`
	FollowingPrompts                   []string          `json:"following_prompts"`
	FollowingReports                   []json.RawMessage `json:"following_reports"`
}

const invisibleDir = "testdata/2.1.332/invisible"

func invisibleCases(t *testing.T, name string) []invisibleCase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(invisibleDir, name, "outcome.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []invisibleCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	want := 39
	if strings.HasPrefix(name, "extra_") {
		want = 12
	}
	if len(cases) != want {
		t.Fatalf("%s: %d cases, want %d", name, len(cases), want)
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.Case] || !strings.HasSuffix(name, c.Session) || len(c.Prompts) != 1 || len(c.Reports) != 1 ||
			len(c.FollowingPrompts) != 1 || len(c.FollowingReports) != 1 || c.FollowingPrompts[0] != c.After {
			t.Fatalf("%s: repeated/incomplete/combined capture %+v", name, c)
		}
		seen[c.Case] = true
		if c.Confirmed && len(c.FirstPrompts) != 0 || !c.Confirmed && len(c.FirstPrompts) != 1 {
			t.Fatalf("%s/%s: first Enter: %q, confirmed %v", name, c.Case, c.FirstPrompts, c.Confirmed)
		}
	}
	return cases
}

func invisibleCodec(name string, report json.RawMessage) *codec {
	var p payload
	json.Unmarshal(report, &p)
	spec := agent.Spec{TakenIn: true, ResumeID: p.SessionID}
	if strings.Contains(name, "confined") {
		spec.Confine = &agent.Confinement{}
	}
	return (&Adapter{}).NewCodec(spec).(*codec)
}

// Replay actual UserPromptSubmit payloads, both on the current codec and
// after a daemon reconnect with the exact recorded paste. The CLI's first
// Enter/confirmation observations and independent following prompt are
// retained with every case; joining/selector characters in valid text stay
// distinct from a modified prompt.
func TestInvisibleCharacterCaptures(t *testing.T) {
	for _, mode := range []string{"ordinary", "confined", "extra_ordinary", "extra_confined"} {
		for _, phase := range []string{"start", "resume"} {
			name := mode + "_" + phase
			for _, mc := range invisibleCases(t, name) {
				t.Run(name+"/"+mc.Case, func(t *testing.T) {
					if got := normalize(shown(mc.Pasted)); got != normalize(unwrapPaste(mc.Prompts[0])) {
						t.Fatalf("paste %q reports as %q, captured %q", mc.Pasted, got, mc.Prompts[0])
					}
					for _, reconnect := range []bool{false, true} {
						c := invisibleCodec(name, mc.Reports[0])
						paste := mc.Pasted
						a, err := c.Input(agent.Input{ID: "invisible", Text: mc.Text, Written: reconnect, WrittenText: &paste, Earlier: reconnect})
						if err != nil || !reconnect && (len(a.Keys) != 1 || a.Keys[0].Paste != paste || a.InputText["invisible"] != paste) || reconnect && len(a.Keys) != 0 {
							t.Fatalf("reconnect=%v paste: %+v, %v; captured %q", reconnect, a, err, paste)
						}
						a = c.Decode(agent.Hook, envelope("captured", "", mc.Reports[0]))
						if summary(a) != "turn(caller)" || a.Events[0].Input != "invisible" || c.sent != nil || c.holdsBox() || len(c.pasted) != 0 {
							t.Fatalf("reconnect=%v: %+v; sent %+v, holds=%v, pasted %+v", reconnect, a, c.sent, c.holdsBox(), c.pasted)
						}
						if a := c.Tick(time.Now().Add(time.Hour)); len(a.Events) != 0 || len(a.Keys) != 0 {
							t.Fatalf("delivered input expired or wrote keys: %+v", a)
						}
					}
					if strings.ContainsAny(mc.Prompts[0], "\u200d\ufe0f") {
						c := invisibleCodec(name, mc.Reports[0])
						c.Input(agent.Input{ID: "visible", Text: mc.Text})
						// Deliberately mutate a captured report: losing an emoji's
						// selector or a language's joiner must not claim its input.
						other := strings.NewReplacer("\u200d", "", "\ufe0f", "").Replace(mc.Prompts[0])
						if by, id := c.starter(other); by == agent.ByCaller {
							t.Fatalf("modified visible text claimed %q: %q", id, other)
						}
					}
				})
			}
		}
	}
}

// A live paste can confirm the captured cleaned editor with another Enter.
// A reconnected paste still has no authority to submit it: expiry retains
// that editor and rejects later text rather than appending to it.
func TestInvisibleConfirmationDoesNotCombineTheNextInput(t *testing.T) {
	for _, name := range []string{"consecutive_ordinary_start", "consecutive_ordinary_resume", "consecutive_confined_start", "consecutive_confined_resume"} {
		var mc struct {
			Text, Pasted, After string
			FirstReports        []json.RawMessage `json:"first_reports"`
			Reports             []json.RawMessage `json:"reports"`
		}
		b, err := os.ReadFile(filepath.Join(invisibleDir, name, "outcome.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &mc); err != nil {
			t.Fatal(err)
		}
		if len(mc.FirstReports) != 0 || len(mc.Reports) != 1 {
			t.Fatalf("%s: baseline did not hold then combine the input", name)
		}
		var combined payload
		json.Unmarshal(mc.Reports[0], &combined)
		if combined.Prompt != shown(mc.Pasted)+mc.After {
			t.Fatalf("%s: baseline report %q, want concatenation of %q and %q", name, combined.Prompt, shown(mc.Pasted), mc.After)
		}
		confirmed := invisibleWarning(t, strings.TrimPrefix(name, "consecutive_"))
		if confirmed.Text != mc.Text || confirmed.Pasted != mc.Pasted {
			t.Fatal("warning and confirmed captures have different pastes")
		}
		for _, reconnect := range []bool{false, true} {
			c := invisibleCodec(name, confirmed.Reports[0])
			paste := mc.Pasted
			c.Input(agent.Input{ID: "held", Text: mc.Text, Written: reconnect, WrittenText: &paste})
			c.watch = true
			now := time.Now()
			c.Tick(now)
			if a := c.Tick(now.Add(pasteSettle)); !reconnect && keysOf(a) != "enter" || reconnect && len(a.Keys) != 0 {
				t.Fatalf("initial Enter reconnect=%v: %+v", reconnect, a)
			}
			screen := readScreen(t, filepath.Join(invisibleDir, name, "first.raw"))
			if !bytes.Contains(screen, []byte("review and press Enter to send")) {
				t.Fatal("capture has no invisible-character confirmation warning")
			}
			c.Decode(agent.Screen, screen)
			if !reconnect {
				c.Tick(now.Add(time.Second))
				a := c.Tick(now.Add(time.Second + screenSettle))
				if len(a.Keys) != 1 || keysOf(a) != "enter" {
					t.Fatalf("%s: normalized warning: %+v, want one Enter", name, a)
				}
				a = c.Decode(agent.Hook, envelope("confirmed", "", confirmed.Reports[0]))
				if summary(a) != "turn(caller)" || a.Events[0].Input != "held" || c.sent != nil || c.holdsBox() || len(c.pasted) != 0 {
					t.Fatalf("%s: confirmed report did not release its input: %+v", name, a)
				}
				if a, err := c.Input(agent.Input{ID: "next", Text: confirmed.After}); err != nil || len(a.Keys) != 0 {
					t.Fatalf("following input during turn: %+v, %v", a, err)
				}
				// The matrix retains start hooks, not completions. Simulate
				// the end at the internal lifecycle seam, not as a CLI payload.
				a = c.track(c.runningPrompt, c.events(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed}))
				if len(a.Keys) != 1 || a.Keys[0].Paste != confirmed.After {
					t.Fatalf("following paste was not independent: %+v", a)
				}
				a = c.Decode(agent.Hook, envelope("following", "", confirmed.FollowingReports[0]))
				if summary(a) != "turn(caller)" || a.Events[0].Input != "next" {
					t.Fatalf("following captured report: %+v", a)
				}
				continue
			}
			heldTurnEnds(t, c, now.Add(time.Second), 2*DefaultInputTimeout, name)
			for _, again := range []bool{false, true} {
				if again {
					c = invisibleCodec(name, mc.Reports[0])
					c.Input(agent.Input{ID: "held", Text: mc.Text, Written: true, WrittenText: &paste})
				}
				a, err := c.Input(agent.Input{ID: "next", Text: mc.After})
				if err != nil || len(a.Keys) != 0 || len(a.Events) != 1 || a.Events[0].Input != "next" || a.Events[0].Reason != agent.NotDelivered {
					t.Fatalf("next input reconnect=%v again=%v: %+v, %v", reconnect, again, a, err)
				}
			}
		}
	}
}

// These prompts came from the real CLI, before #916. Matching must use
// what that CLI reports, while the paste and persisted WrittenText retain
// every character (image recognition happens before invisible removal).
func TestInvisibleMentionPromptsAreAttributed(t *testing.T) {
	for _, name := range []string{"mention_ordinary", "mention_restricted_pasted", "mention_unrestricted_pasted"} {
		for _, mc := range mentionCases(t, name) {
			if mc.Case != "after_invisible" && mc.Case != "after_escape" {
				continue
			}
			t.Run(name+"/"+mc.Session+"/"+mc.Case, func(t *testing.T) {
				fresh := func() *codec {
					if name == "mention_ordinary" {
						return started(t)
					}
					return confinedCodec(t)
				}
				c := fresh()
				a, err := c.Input(agent.Input{ID: "invisible", Text: mc.Text})
				if err != nil || len(a.Keys) != 1 || a.Keys[0].Paste != mc.Pasted || a.InputText["invisible"] != mc.Pasted {
					t.Fatalf("paste: %+v, %v; captured %q", a, err, mc.Pasted)
				}
				for _, reconnect := range []bool{false, true} {
					if reconnect {
						c = fresh()
						paste := mc.Pasted
						if a, err := c.Input(agent.Input{ID: "invisible", Text: mc.Text, Written: true, WrittenText: &paste, Earlier: true}); err != nil || len(a.Keys) != 0 {
							t.Fatalf("reconnect: %+v, %v", a, err)
						}
					}
					if by, id := c.starter(mc.Prompt); by != agent.ByCaller || id != "invisible" || c.sent != nil || len(c.pasted) != 0 {
						t.Fatalf("reconnect=%v: prompt %q: %v/%q, sent %+v, pasted %+v", reconnect, mc.Prompt, by, id, c.sent, c.pasted)
					}
				}
			})
		}
	}
}

func TestEquivalentInvisiblePromptsKeepTheirOrder(t *testing.T) {
	for _, mc := range mentionCases(t, "mention_restricted_pasted") {
		if mc.Case != "after_invisible" {
			continue
		}
		for _, earlier := range []bool{false, true} {
			for _, saved := range []bool{false, true} {
				c := confinedCodec(t)
				for i, text := range []string{mc.Text, strings.ReplaceAll(mc.Text, "\u200b", ""), mc.Text} {
					paste := c.pasteText(text)
					var recorded *string
					if saved {
						recorded = &paste
					}
					_, err := c.Input(agent.Input{ID: []string{"first", "second", "third"}[i], Text: text, Written: true, WrittenText: recorded, Earlier: earlier})
					if err != nil {
						t.Fatal(err)
					}
				}
				for _, want := range []string{"first", "second", "third"} {
					if by, id := c.starter(mc.Prompt); by != agent.ByCaller || id != want {
						t.Fatalf("%s earlier=%v saved=%v: got %v/%q, want %q", mc.Session, earlier, saved, by, id, want)
					}
				}
			}
		}
	}
}

func TestInvisibleNormalizationDoesNotConsumeATaskNotification(t *testing.T) {
	file := filepath.Join("testdata/2.1.322", held+"07-UserPromptSubmit.json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var p payload
	if err := json.Unmarshal(b, &p); err != nil || !notification(p.Prompt) {
		t.Fatalf("captured notification: %v", err)
	}
	for _, text := range []string{p.Prompt + "\u200b", strings.Replace(p.Prompt, "<task-", "<task-\u200b", 1)} {
		for _, reconnect := range []bool{false, true} {
			c := (&Adapter{}).NewCodec(agent.Spec{TakenIn: true, ResumeID: p.SessionID}).(*codec)
			paste := c.pasteText(text)
			a, err := c.Input(agent.Input{ID: "unsubmitted", Text: text, Written: reconnect, WrittenText: &paste})
			if err != nil || c.sent == nil || !reconnect && len(a.Keys) != 1 {
				t.Fatalf("paste reconnect=%v: %+v, %v", reconnect, a, err)
			}
			a = c.Decode(agent.Hook, envelope("notification", file, b))
			if len(a.Events) == 0 || a.Events[0].StartedBy != agent.ByAgent || a.Events[0].Input != "" || c.sent == nil || len(c.pasted) != 1 {
				t.Fatalf("notification consumed the editor reconnect=%v: %+v, sent %+v, pasted %+v", reconnect, a, c.sent, c.pasted)
			}
		}
	}
}

// A deliberately mutated captured report models an unknown normalization,
// not an observed CLI behavior. Such ambiguity cannot be positive evidence
// that a later held input was submitted, releasing that editor's fence.
func TestAmbiguousInvisibleReportDoesNotReleaseALaterInput(t *testing.T) {
	for _, name := range []string{"extra_ordinary_start", "extra_ordinary_resume", "extra_confined_start", "extra_confined_resume"} {
		for _, mc := range invisibleCases(t, name) {
			if mc.Case != "arabic_joiner" {
				continue
			}
			c := invisibleCodec(name, mc.Reports[0])
			for i, text := range []string{mc.Text, strings.ReplaceAll(mc.Text, "\u200d", "")} {
				paste := c.pasteText(text)
				c.Input(agent.Input{ID: []string{"earlier", "later"}[i], Text: text, Written: true, WrittenText: &paste})
			}
			var report map[string]any
			json.Unmarshal(mc.Reports[0], &report)
			report["prompt"] = strings.ReplaceAll(mc.Prompts[0], "\u200d", "")
			mutated, _ := json.Marshal(report)
			a := c.Decode(agent.Hook, envelope("mutated", "", mutated))
			if len(a.Events) == 0 || a.Events[0].StartedBy != agent.ByTerminal || a.Events[0].Input != "" || len(c.unconfirmed) != 2 || len(c.pasted) != 2 || c.sent == nil {
				t.Fatalf("%s: ambiguous report consumed a pending input: %+v, unconfirmed %q, pasted %+v", name, a, c.unconfirmed, c.pasted)
			}
		}
	}
}

func invisibleWarning(t *testing.T, mode string) invisibleCase {
	t.Helper()
	for _, mc := range invisibleCases(t, mode) {
		if mc.Case == "right_override" && mc.Confirmed {
			return mc
		}
	}
	t.Fatal("missing confirmed right-override capture")
	return invisibleCase{}
}

// Deliberately altered state/screens model handoff uncertainty and another
// person's edit; no variant below is a new observation of CLI behavior.
func TestInvisibleWarningPreservesNativeHolds(t *testing.T) {
	for _, mode := range []string{"ordinary_start", "ordinary_resume", "confined_start", "confined_resume"} {
		for _, hold := range []string{"reconnect", "uncertain-paste", "uncertain-enter", "expired", "different-editor"} {
			t.Run(mode+"/"+hold, func(t *testing.T) {
				mc := invisibleWarning(t, mode)
				c := invisibleCodec(mode, mc.Reports[0])
				paste := mc.Pasted
				a, err := c.Input(agent.Input{ID: "held", Text: mc.Text, Written: hold == "reconnect", WrittenText: &paste})
				if err != nil {
					t.Fatal(err)
				}
				c.watch = true
				now := time.Now()
				if hold == "uncertain-paste" {
					a.KeysFailed(false)
				}
				c.Tick(now)
				a = c.Tick(now.Add(pasteSettle))
				if hold == "uncertain-enter" {
					if a.KeysFailed == nil {
						t.Fatal("no Enter handoff")
					}
					a.KeysFailed(false)
				}
				raw := readScreen(t, filepath.Join(invisibleDir, "consecutive_"+mode, "first.raw"))
				if hold == "different-editor" {
					raw = bytes.ReplaceAll(raw, []byte("right_override"), []byte("different_text"))
				}
				if hold == "expired" {
					heldTurnEnds(t, c, now.Add(time.Second), 2*DefaultInputTimeout, "before late screen")
				}
				c.Decode(agent.Screen, raw)
				if hold != "expired" {
					c.Tick(now.Add(time.Second))
				}
				if hold == "expired" {
					quiet(t, c, now.Add(3*DefaultInputTimeout+time.Second), 2*DefaultInputTimeout, "expired warning")
				} else {
					heldTurnEnds(t, c, now.Add(time.Second+100*time.Millisecond), 2*DefaultInputTimeout, "unconfirmed warning")
				}
				a, err = c.Input(agent.Input{ID: "following", Text: mc.After})
				if err != nil || len(a.Keys) != 0 || len(a.Events) != 1 || a.Events[0].Reason != agent.NotDelivered || a.Events[0].Input != "following" {
					t.Fatalf("held editor accepted following text: %+v %v", a, err)
				}
			})
		}
	}
}
