package claudecode

import (
	"bytes"
	"fmt"
	"path/filepath"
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
			{TrustFiles: []string{".claude/settings.json", ".claude/skills", ".claude/agents"}},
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
				if strings.HasSuffix(name, "_settings") && !strings.Contains(reason, ".claude/settings.json") {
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
			c := screenCodec("/tmp/capture-work/sessions/" + tc.dir)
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
