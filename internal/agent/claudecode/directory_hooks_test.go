package claudecode

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// Replay the four real directory-hook dialogs from #2225. Refusal must
// happen as soon as the dialog settles, independently of the start timeout
// or any trust bypass that can answer the ordinary file-only dialog.
func TestDirectoryHooksDialogFailsTheStart(t *testing.T) {
	for _, name := range []string{"skills", "agents", "skills_settings", "agents_settings"} {
		capture := "trust_dir_hooks_" + name
		for i, spec := range []agent.Spec{
			{},
			{TrustFiles: []string{".claude/settings.json"}},
			{Confine: &agent.Confinement{}},
			{NoProjectSettings: true},
		} {
			t.Run(fmt.Sprintf("%s/spec%d", name, i), func(t *testing.T) {
				spec.Dir = "/tmp/capture-work/sessions/" + capture
				c := (&Adapter{}).NewCodec(spec).(*codec)
				c.Open()
				chunks, _ := filepath.Glob(filepath.Join("testdata", "2.1.341", capture, "screen-*.raw"))
				if len(chunks) == 0 {
					t.Fatal("no captured screens")
				}
				var all Actions
				var drawn, ended time.Time
				now := time.Now()
				for _, p := range chunks {
					if filepath.Base(p) == "screen-04.raw" {
						drawn = now
					}
					all = merge(all, c.Decode(agent.Screen, readScreen(t, p)))
					for range 4 {
						now = now.Add(time.Second)
						a := c.Tick(now)
						if len(a.Events) > 0 && ended.IsZero() {
							ended = now
						}
						all = merge(all, a)
					}
				}
				if keysOf(all) != "" || len(all.Events) != 1 {
					t.Fatalf("keys %q events %+v; want no key and one refusal", keysOf(all), all.Events)
				}
				e := all.Events[0]
				if e.Kind != agent.SessionEnded || e.Reason != agent.BlockedAtStart || len(e.Trust) != 0 {
					t.Fatalf("event %+v; want blocked at start without offering directory trust", e)
				}
				reason := strings.Split(e.Text, "\n")[0]
				for _, want := range []string{"hooks", ".claude/" + strings.Split(name, "_")[0]} {
					if !strings.Contains(reason, want) {
						t.Errorf("text %q does not name %q", e.Text, want)
					}
				}
				if strings.HasSuffix(name, "_settings") && len(spec.TrustFiles) == 0 && !strings.Contains(reason, ".claude/settings.json") {
					t.Errorf("text %q does not name the settings file", e.Text)
				}
				if drawn.IsZero() || ended.Before(drawn) || ended.Sub(drawn) > screenSettle+2*time.Second {
					t.Fatalf("refused %v after drawing the dialog; want within %v", ended.Sub(drawn), screenSettle+2*time.Second)
				}
			})
		}
	}
}

func TestDirectoryHooksUnknownDialogGetsNoKeyOrReason(t *testing.T) {
	capture := "trust_dir_hooks_skills"
	chunks, _ := filepath.Glob(filepath.Join("testdata", "2.1.341", capture, "screen-*.raw"))
	var raw []byte
	for _, p := range chunks {
		raw = append(raw, readScreen(t, p)...)
	}
	if !bytes.Contains(raw, []byte(".claude/skills")) {
		t.Fatal("capture no longer names .claude/skills")
	}
	for _, tc := range []struct {
		name string
		dir  string
		raw  []byte
	}{
		{"unknown directory", capture, bytes.ReplaceAll(raw, []byte(".claude/skills"), []byte(".claude/foobar"))},
		{"unknown warning", capture, bytes.ReplaceAll(raw, []byte("hooks"), []byte("other"))},
		{"another workspace", "another_workspace", raw},
		{"text after footer", capture, append(bytes.Clone(raw), []byte("\r\nOther text\r\n")...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := (&Adapter{}).NewCodec(agent.Spec{Dir: "/tmp/capture-work/sessions/" + tc.dir,
				TrustFiles: []string{".claude/skills", ".claude/agents", ".claude/commands", ".claude/foobar", ".claude/settings.json"}}).(*codec)
			c.Open()
			var all Actions
			all = merge(all, c.Decode(agent.Screen, tc.raw))
			now := time.Now()
			for i := range 5 {
				all = merge(all, c.Tick(now.Add(time.Duration(i)*time.Second)))
			}
			if keysOf(all) != "" || len(all.Events) != 0 {
				t.Fatalf("keys %q events %+v; want unknown dialog left alone", keysOf(all), all.Events)
			}
		})
	}
}

// The four real recordings stop at the initial dialog. All declarations must
// be trusted to send Down; Enter still waits for an observed cursor redraw.
func TestDirectoryHooksExactTrust(t *testing.T) {
	for _, version := range []string{"2.1.341", "2.1.347"} {
		t.Run(version, func(t *testing.T) { testDirectoryHooksExactTrust(t, version) })
	}
}

func testDirectoryHooksExactTrust(t *testing.T, version string) {
	for _, name := range []string{"skills", "agents", "skills_settings", "agents_settings"} {
		capture := "trust_dir_hooks_" + name
		directory := ".claude/" + strings.Split(name, "_")[0]
		declarations := []string{directory}
		if strings.HasSuffix(name, "_settings") {
			declarations = append([]string{".claude/settings.json"}, declarations...)
		}
		for mask := 0; mask < 1<<len(declarations); mask++ {
			var trusted, missing []string
			for i, declaration := range declarations {
				if mask&(1<<i) != 0 {
					trusted = append(trusted, declaration)
				} else {
					missing = append(missing, declaration)
				}
			}
			t.Run(fmt.Sprintf("%s/%d", name, mask), func(t *testing.T) {
				keys, events := replayTrustOf(t, version, capture, agent.Spec{TrustFiles: trusted})
				if len(missing) == 0 {
					if keys != "down" || len(events) != 0 {
						t.Fatalf("keys %q events %+v; want Down only and no refusal", keys, events)
					}
					return
				}
				if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart {
					t.Fatalf("keys %q events %+v; want one immediate refusal", keys, events)
				}
				reason := strings.Split(events[0].Text, "\n")[0]
				for _, declaration := range missing {
					if !strings.Contains(reason, declaration) {
						t.Errorf("reason %q omits untrusted declaration %q", reason, declaration)
					}
				}
				for _, declaration := range trusted {
					if strings.Contains(reason, declaration) {
						t.Errorf("reason %q calls trusted declaration %q untrusted", reason, declaration)
					}
				}
			})
		}
	}
}

func TestDirectoryHooksCommands(t *testing.T) {
	for _, name := range []string{"trust_command_hooks", "trust_command_hooks_settings"} {
		declarations := []string{".claude/commands"}
		if strings.HasSuffix(name, "_settings") {
			declarations = append([]string{".claude/settings.json"}, declarations...)
		}
		for mask := 0; mask < 1<<len(declarations); mask++ {
			var trusted, missing []string
			for i, declaration := range declarations {
				if mask&(1<<i) != 0 {
					trusted = append(trusted, declaration)
				} else {
					missing = append(missing, declaration)
				}
			}
			keys, events := replayTrustOf(t, "2.1.348", name, agent.Spec{TrustFiles: trusted})
			if len(missing) == 0 {
				if keys != "down" || len(events) != 0 {
					t.Fatalf("%s: keys %q events %+v; want Down only", name, keys, events)
				}
			} else if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart ||
				!strings.Contains(strings.Split(events[0].Text, "\n")[0], strings.Join(missing, ", ")) {
				t.Fatalf("%s: keys %q events %+v; want refusal naming %v", name, keys, events, missing)
			}
		}
	}
}

func TestDirectoryHooksTrustIsExact(t *testing.T) {
	for _, directory := range []string{"skills", "agents"} {
		entry := ".claude/" + directory
		for _, variant := range []string{".claude", entry + "/child", strings.ToUpper(entry), entry + "-other", entry + "/", "./" + entry, " " + entry, entry + " "} {
			keys, events := replayTrustOf(t, "2.1.341", "trust_dir_hooks_"+directory, agent.Spec{TrustFiles: []string{variant}})
			if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart {
				t.Fatalf("trust %q: keys %q events %+v; want refusal", variant, keys, events)
			}
		}
	}
}

func TestHomeTrustDialogNeverAnswered(t *testing.T) {
	for _, capture := range []string{"trust_home", "trust_home_settings", "trust_home_command_hooks"} {
		for _, spec := range []agent.Spec{{}, {TrustFiles: []string{".claude/skills", ".claude/agents", ".claude/commands", ".claude/settings.json", ".claude/settings.local.json", ".mcp.json"}}, {Confine: &agent.Confinement{}}, {NoProjectSettings: true}} {
			keys, events := replayTrustOf(t, "2.1.348", capture, spec)
			if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart || len(events[0].Trust) != 0 ||
				!strings.Contains(strings.Split(events[0].Text, "\n")[0], "home-folder") {
				t.Fatalf("%s: keys %q events %+v; want immediate home-folder refusal", capture, keys, events)
			}
		}
	}
}

// Derived redraws of a real captured dialog exercise the shared key state
// machine. They are not claimed as additional live CLI captures.
func TestDirectoryHooksWaitForCursorRedraw(t *testing.T) {
	for _, capture := range []string{"trust_dir_hooks_skills", "trust_dir_hooks_agents_settings"} {
		chunks, _ := filepath.Glob(filepath.Join("testdata", "2.1.341", capture, "screen-*.raw"))
		var raw []byte
		for _, p := range chunks {
			raw = append(raw, readScreen(t, p)...)
		}
		spec := agent.Spec{Dir: "/tmp/capture-work/sessions/" + capture, TrustFiles: []string{".claude/skills", ".claude/agents", ".claude/settings.json"}}
		c := (&Adapter{}).NewCodec(spec).(*codec)
		c.Open()
		keys, now := settle(c, raw, time.Now())
		if keys != "down" {
			t.Fatalf("initial keys %q; want Down", keys)
		}
		if keys, _ := settle(c, []byte("\x1b[?25l"), now); keys != "" {
			t.Fatalf("keys %q before a cursor redraw", keys)
		}
		screen, ok := renderScreen(raw)
		if !ok {
			t.Fatal("cannot render capture")
		}
		cursor, yes, _, ok := readTrustDialog(screen, spec.Dir, directoryHookFiles)
		if !ok || cursor == yes {
			t.Fatal("unexpected captured choices")
		}
		var redraw strings.Builder
		redraw.WriteString("\x1b[2J\x1b[H")
		choice := 0
		for _, line := range screen {
			text := line.text
			trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), cursorMark))
			if slices.Contains([]string{trustNo, trustYes}, trimmed) {
				text = "  " + trimmed
				if choice == yes {
					text = cursorMark + " " + trimmed
				}
				choice++
			}
			if line.weight == bold {
				redraw.WriteString("\x1b[1m")
			}
			redraw.WriteString(text + "\x1b[0m\r\n")
		}
		if keys, _ := settle(c, []byte(redraw.String()), now.Add(5*time.Second)); keys != "enter" {
			t.Fatalf("keys %q after Yes redraw; want Enter", keys)
		}
	}
}

// Derived mutations put a directory in both the hooks warning and the load
// line of a real settings dialog. They must not fall through to the ordinary
// file-only parser, even with exact trust or its launch-option bypasses.
func TestDirectoryHooksCannotUseFileOnlyBypass(t *testing.T) {
	capture := "trust_hooks_refused"
	chunks, _ := filepath.Glob(filepath.Join("testdata", "2.1.329", capture, "screen-*.raw"))
	if len(chunks) == 0 {
		t.Fatal("no captured screens")
	}
	var raw []byte
	for _, p := range chunks {
		raw = append(raw, readScreen(t, p)...)
	}
	if !bytes.Contains(raw, []byte(".claude/settings.json")) {
		t.Fatal("capture has no settings declaration")
	}
	for _, directory := range []string{".claude/skills", ".claude/agents", ".claude/commands", ".claude/unknown", ".claude/skills/child"} {
		// Pad within the old field width to preserve later absolute columns.
		replacement := fmt.Sprintf("%-20s", directory)
		changed := bytes.ReplaceAll(raw, []byte(".claude/settings.json"), []byte(replacement))
		for _, spec := range []agent.Spec{{TrustFiles: []string{directory}}, {Confine: &agent.Confinement{}}, {NoProjectSettings: true}} {
			spec.Dir = "/tmp/capture-work/sessions/" + capture
			c := (&Adapter{}).NewCodec(spec).(*codec)
			c.Open()
			var all Actions
			all = merge(all, c.Decode(agent.Screen, changed))
			now := time.Now()
			for i := range 5 {
				all = merge(all, c.Tick(now.Add(time.Duration(i)*time.Second)))
			}
			if keysOf(all) != "" || len(all.Events) != 0 {
				t.Fatalf("directory %q spec %+v: keys %q events %+v; want unknown dialog left alone", directory, spec, keysOf(all), all.Events)
			}
		}
	}
}
