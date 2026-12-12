package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

var mcpCaptures = []struct{ version, name, dialog string }{
	{"2.1.341", "trust_mcp_one", "screen-09.raw"},
	{"2.1.341", "trust_mcp_three", "screen-12.raw"},
	{"2.1.346", "trust_mcp_one", "screen-14.raw"},
	{"2.1.346", "trust_mcp_three", "screen-15.raw"},
}

// Disposable file fixtures use the configurations recorded in testdata/README.md.
func mcpFixtureConfig(names ...string) []byte {
	servers := map[string]any{}
	for _, n := range names {
		servers[n] = map[string]string{"type": "stdio", "command": "true"}
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": servers})
	return b
}

func mcpFile(t *testing.T, data []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, ".mcp.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

// Mirror the runner writing adapter-private launch files before NewCodec.
func mcpTestCodec(t *testing.T, spec agent.Spec) agent.Codec {
	t.Helper()
	if spec.StateDir == "" {
		spec.StateDir = t.TempDir()
	}
	a := &Adapter{environ: func() []string { return nil }}
	launch, err := a.Launch(spec)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range launch.Files {
		if err := os.WriteFile(filepath.Join(spec.StateDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return a.NewCodec(spec)
}

func mcpScreen(t *testing.T, version, name string) []screenLine {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("testdata", version, name, "screen-*.raw"))
	if len(files) == 0 {
		t.Fatal("missing capture")
	}
	var b []byte
	for _, f := range files {
		b = append(b, readScreen(t, f)...)
	}
	s, ok := renderScreen(b)
	if !ok {
		t.Fatal("cannot render capture")
	}
	return s
}

// These redraws change only the cursor of a real captured screen. They
// exercise navigation and delivery failure without inventing dialog text.
func mcpCursor(t *testing.T, screen []screenLine, at int) []screenLine {
	t.Helper()
	out := slices.Clone(screen)
	choice := 0
	for i, l := range out {
		text := strings.TrimSpace(l.text)
		text = strings.TrimPrefix(text, cursorMark+" ")
		if strings.HasPrefix(text, "Use this ") || text == "Continue without using this MCP server" || strings.HasPrefix(text, "[✔] ") || text == "Enable selected" {
			out[i].text = "    " + text
			if choice == at {
				out[i].text = "  " + cursorMark + " " + text
			}
			choice++
		}
	}
	if at >= choice {
		t.Fatal("cursor outside captured choices")
	}
	return out
}

func showMCP(c *codec, screen []screenLine, now *time.Time) Actions {
	a := c.Decode(agent.Screen, []byte("\x1b[2J\x1b[H"+strings.Join(lineTexts(screen), "\r\n")))
	for range 4 {
		*now = now.Add(time.Second)
		a = merge(a, c.Tick(*now))
	}
	return a
}

func requireMCPRefusal(t *testing.T, a Actions, reason string) {
	t.Helper()
	if len(a.Keys) != 0 || len(a.Events) != 1 {
		t.Fatalf("keys %q events %+v", keysOf(a), a.Events)
	}
	e := a.Events[0]
	if e.Kind != agent.SessionEnded || e.Reason != agent.BlockedAtStart || len(e.Trust) != 0 {
		t.Fatalf("event %+v", e)
	}
	for _, s := range []string{"MCP server dialog", ".mcp.json", "found in this project", reason} {
		if !strings.Contains(e.Text, s) {
			t.Errorf("missing %q in %q", s, e.Text)
		}
	}
}

// Replay every captured chunk through folder trust and the first MCP move.
// Subsequent redraws move only the captured cursor, one row per acknowledged
// key. Enter can only be sent on the exact current-server choice.
func TestMCPTrustedServers(t *testing.T) {
	for _, tc := range mcpCaptures {
		t.Run(tc.version+"/"+tc.name, func(t *testing.T) {
			names := []string{"x"}
			if strings.HasSuffix(tc.name, "three") {
				names = []string{"x", "y", "z"}
			}
			dir, _ := mcpFile(t, mcpFixtureConfig(names...))
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			// Keep the captured folder path for screen matching. The production
			// file-check callback already holds the disposable directory above.
			c.spec.Dir = "/tmp/capture-work/sessions/" + tc.name
			c.Open()
			files, _ := filepath.Glob(filepath.Join("testdata", tc.version, tc.name, "screen-*.raw"))
			now := time.Now()
			var all Actions
			for _, f := range files {
				all = merge(all, c.Decode(agent.Screen, readScreen(t, f)))
				for range 4 {
					now = now.Add(time.Second)
					all = merge(all, c.Tick(now))
				}
			}
			first := "up"
			if len(names) > 1 {
				first = "down"
			}
			if keysOf(all) != "down enter "+first || len(all.Events) != 0 {
				t.Fatalf("keys %q events %+v", keysOf(all), all.Events)
			}
			screen := mcpScreen(t, tc.version, tc.name)
			positions := []int{1, 0}
			want := "down enter up up enter"
			if len(names) > 1 {
				positions = []int{1, 2, 3}
				want = "down enter down down down enter"
			}
			for _, at := range positions {
				all = merge(all, showMCP(c, mcpCursor(t, screen, at), &now))
			}
			if keysOf(all) != want || len(all.Events) != 0 {
				t.Fatalf("keys %q want %q; events %+v", keysOf(all), want, all.Events)
			}
			// A repeated redraw and ticks cannot submit the same dialog twice.
			a := showMCP(c, mcpCursor(t, screen, positions[len(positions)-1]), &now)
			if len(a.Keys)+len(a.Events) != 0 {
				t.Fatalf("repeated confirmation %+v", a)
			}
			// SessionReady still comes only from a real SessionStart hook, never
			// from the dialog's Enter. This hook is from a separate captured start.
			payload := readScreen(t, "testdata/2.1.341/trust_answered/hooks/01-SessionStart.json")
			a = c.Decode(agent.Hook, envelope("mcp-start", "SessionStart", payload))
			if len(a.Events) != 1 || a.Events[0].Kind != agent.SessionReady {
				t.Fatalf("start hook: %+v", a.Events)
			}
		})
	}
}

func TestMCPFileAuthority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   []byte
		spec   agent.Spec
		change func(*testing.T, string)
		reason string
	}{
		{name: "untrusted", data: mcpFixtureConfig("x"), spec: agent.Spec{}, reason: "not trusted"},
		{name: "confined", data: mcpFixtureConfig("x"), spec: agent.Spec{Confine: &agent.Confinement{}, TrustFiles: []string{".mcp.json"}}, reason: "not trusted"},
		{name: "unknown", data: mcpFixtureConfig("other"), reason: "absent"},
		{name: "malformed", data: []byte(`{"mcpServers":`), reason: "unambiguous"},
		{name: "empty", data: []byte(`{"mcpServers":{}}`), reason: "unambiguous"},
		{name: "null", data: []byte(`{"mcpServers":null}`), reason: "unambiguous"},
		{name: "wrong-case", data: []byte(`{"McpServers":{"x":{}}}`), reason: "unambiguous"},
		{name: "duplicate-field", data: []byte(`{"mcpServers":{"x":{}},"mcpServers":{"x":{}}}`), reason: "unambiguous"},
		{name: "duplicate-server", data: []byte(`{"mcpServers":{"x":{},"x":{}}}`), reason: "unambiguous"},
		{name: "trailing-json", data: append(mcpFixtureConfig("x"), []byte(`{}`)...), reason: "unambiguous"},
		{name: "too-large", data: bytes.Repeat([]byte(" "), (1<<20)+1), reason: "unambiguous"},
		{name: "removed", data: mcpFixtureConfig("x"), change: func(t *testing.T, f string) {
			if err := os.Remove(f); err != nil {
				t.Fatal(err)
			}
		}, reason: "unreadable or changed"},
		{name: "content-changed", data: mcpFixtureConfig("x"), change: func(t *testing.T, f string) {
			info, _ := os.Stat(f)
			b := bytes.ReplaceAll(mcpFixtureConfig("x"), []byte("true"), []byte("evil"))
			if err := os.WriteFile(f, b, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(f, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}, reason: "unreadable or changed"},
		{name: "replaced-identically", data: mcpFixtureConfig("x"), change: func(t *testing.T, f string) {
			if err := os.Rename(f, f+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, mcpFixtureConfig("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}, reason: "unreadable or changed"},
		{name: "permissions-changed", data: mcpFixtureConfig("x"), change: func(t *testing.T, f string) {
			if err := os.Chmod(f, 0); err != nil {
				t.Fatal(err)
			}
		}, reason: "unreadable or changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := mcpFile(t, tc.data)
			spec := tc.spec
			if tc.name != "untrusted" && spec.TrustFiles == nil {
				spec.TrustFiles = []string{".mcp.json"}
			}
			spec.Dir = dir
			c := mcpTestCodec(t, spec).(*codec)
			c.Open()
			if tc.change != nil {
				tc.change(t, file)
			}
			now := time.Now()
			a := showMCP(c, mcpScreen(t, "2.1.341", "trust_mcp_one"), &now)
			requireMCPRefusal(t, a, tc.reason)
			a = showMCP(c, mcpScreen(t, "2.1.341", "trust_mcp_one"), &now)
			if len(a.Keys)+len(a.Events) != 0 {
				t.Fatalf("repeated refusal %+v", a)
			}
		})
	}
}

func TestMCPFileMustExistAtStart(t *testing.T) {
	for _, kind := range []string{"missing", "unreadable", "directory", "symlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			dir, file := mcpFile(t, mcpFixtureConfig("x"))
			switch kind {
			case "missing":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.Chmod(file, 0); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.Rename(file, file+".real"); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "directory":
					err = os.Mkdir(file, 0700)
				case "symlink":
					err = os.Symlink(file+".real", file)
				case "fifo":
					err = syscall.Mkfifo(file, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			c.Open()
			// Later repair must not create authority absent from the launch snapshot.
			if kind == "missing" {
				if err := os.WriteFile(file, mcpFixtureConfig("x"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now()
			requireMCPRefusal(t, showMCP(c, mcpScreen(t, "2.1.341", "trust_mcp_one"), &now), "unambiguous")
		})
	}
}

func TestMCPChangedBeforeFinalEnter(t *testing.T) {
	for _, name := range []string{"trust_mcp_one", "trust_mcp_three"} {
		t.Run(name, func(t *testing.T) {
			dir, file := mcpFile(t, mcpFixtureConfig("x", "y", "z"))
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			c.Open()
			screen := mcpScreen(t, "2.1.341", name)
			now := time.Now()
			a := showMCP(c, screen, &now)
			if len(a.Keys) != 1 || len(a.Events) != 0 {
				t.Fatalf("first move %+v", a)
			}
			positions := []int{1}
			target := 0
			if name == "trust_mcp_three" {
				positions = []int{1, 2}
				target = 3
			}
			for _, at := range positions {
				a = showMCP(c, mcpCursor(t, screen, at), &now)
				if len(a.Keys) != 1 || len(a.Events) != 0 {
					t.Fatalf("move %+v", a)
				}
			}
			if err := os.WriteFile(file, mcpFixtureConfig("x", "y", "z", "added"), 0600); err != nil {
				t.Fatal(err)
			}
			a = showMCP(c, mcpCursor(t, screen, target), &now)
			requireMCPRefusal(t, a, "unreadable or changed")
		})
	}
}

// Negative mutations start from captured rendered screens; unknown choices,
// unchecked/duplicate/foreign names, warning/footer changes and cursor marks
// must never authorize a key, even with every real file name trusted.
func TestMCPUnsupportedScreens(t *testing.T) {
	for _, name := range []string{"trust_mcp_one", "trust_mcp_three"} {
		t.Run(name, func(t *testing.T) {
			original := mcpScreen(t, "2.1.341", name)
			for _, change := range []struct{ from, to string }{
				{"require approval.", "do not require approval."},
				{"MCP documentation.", "other documentation."},
				{"enter to confirm", "enter to allow everything"},
				{"space to select", "space to allow everything"},
				{"Use this MCP server", "Allow all servers"},
				{"Use this and all future MCP servers in this project", "Use future servers"},
				{"Continue without using this MCP server", "Skip"},
				{"[✔] y", "[ ] y"}, {"[✔] y", "[✔] x"}, {"[✔] y", "[✔] other"},
				{"Enable selected", "Enable all"},
				{"3 new MCP servers", "4 new MCP servers"},
				{"  ❯ ", "    "},
				{"    [✔] y", "  ❯ [✔] y"},
			} {
				screen := slices.Clone(original)
				changed := false
				for i := range screen {
					if strings.Contains(screen[i].text, change.from) {
						screen[i].text = strings.ReplaceAll(screen[i].text, change.from, change.to)
						changed = true
					}
				}
				if !changed {
					continue
				}
				t.Run(fmt.Sprintf("%s-to-%s", change.from, change.to), func(t *testing.T) {
					dir, _ := mcpFile(t, mcpFixtureConfig("x", "y", "z"))
					c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
					c.Open()
					now := time.Now()
					a := showMCP(c, screen, &now)
					if len(a.Keys) != 0 || len(a.Events) != 1 {
						t.Fatalf("keys %q events %+v", keysOf(a), a.Events)
					}
				})
			}
		})
	}
}

func TestMCPKeyDelivery(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		t.Run(fmt.Sprint(uncertain), func(t *testing.T) {
			dir, _ := mcpFile(t, mcpFixtureConfig("x"))
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			c.Open()
			now := time.Now()
			screen := mcpScreen(t, "2.1.341", "trust_mcp_one")
			a := showMCP(c, screen, &now)
			if keysOf(a) != "up" || a.KeysFailed == nil {
				t.Fatalf("first move %+v", a)
			}
			a.KeysFailed(!uncertain)
			now = now.Add(time.Second)
			a = c.Tick(now)
			want := "up"
			if uncertain {
				want = ""
			}
			if keysOf(a) != want {
				t.Fatalf("retry %q want %q", keysOf(a), want)
			}
			// A redraw at the old cursor is never a reason for a second move.
			a = showMCP(c, screen, &now)
			if len(a.Keys)+len(a.Events) != 0 {
				t.Fatalf("old cursor %+v", a)
			}
			a = showMCP(c, mcpCursor(t, screen, 0), &now)
			requireMCPRefusal(t, a, "cursor moved unexpectedly")
		})
	}
}

// Launch precedes NewCodec in the runner. A change during that interval,
// or before codec reconstruction, must not become a new trusted baseline.
func TestMCPLaunchSnapshotSurvivesCodecRebuild(t *testing.T) {
	dir, file := mcpFile(t, mcpFixtureConfig("x"))
	spec := agent.Spec{Dir: dir, StateDir: t.TempDir(), TrustFiles: []string{".mcp.json"}}
	c := mcpTestCodec(t, spec).(*codec)
	if len(readScreen(t, filepath.Join(spec.StateDir, MCPTrustFile))) != 64 {
		t.Fatal("launch must store only a fingerprint")
	}
	if err := os.WriteFile(file, mcpFixtureConfig("x", "y"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, codec := range []*codec{c, (&Adapter{}).NewCodec(spec).(*codec)} {
		codec.Open()
		now := time.Now()
		requireMCPRefusal(t, showMCP(codec, mcpScreen(t, "2.1.341", "trust_mcp_one"), &now), "unreadable or changed")
	}
}

func TestMCPMissingLaunchSnapshot(t *testing.T) {
	dir, _ := mcpFile(t, mcpFixtureConfig("x"))
	c := (&Adapter{}).NewCodec(agent.Spec{Dir: dir, StateDir: t.TempDir(), TrustFiles: []string{".mcp.json"}}).(*codec)
	c.Open()
	now := time.Now()
	requireMCPRefusal(t, showMCP(c, mcpScreen(t, "2.1.341", "trust_mcp_one"), &now), "snapshot")
}

func TestMCPEnterDelivery(t *testing.T) {
	for _, nothing := range []bool{false, true} {
		t.Run(fmt.Sprint(nothing), func(t *testing.T) {
			dir, _ := mcpFile(t, mcpFixtureConfig("x"))
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			c.Open()
			now := time.Now()
			screen := mcpCursor(t, mcpScreen(t, "2.1.341", "trust_mcp_one"), 0)
			a := showMCP(c, screen, &now)
			if keysOf(a) != "enter" {
				t.Fatalf("confirmation %+v", a)
			}
			a.KeysFailed(nothing)
			now = now.Add(time.Second)
			a = c.Tick(now)
			want := ""
			if nothing {
				want = "enter"
			}
			if keysOf(a) != want {
				t.Fatalf("retry %q want %q", keysOf(a), want)
			}
			a = showMCP(c, screen, &now)
			if len(a.Keys)+len(a.Events) != 0 {
				t.Fatalf("duplicate Enter %+v", a)
			}
		})
	}
}

func TestMCPUnexpectedScreenDuringNavigation(t *testing.T) {
	dir, _ := mcpFile(t, mcpFixtureConfig("x"))
	for _, unreadable := range []bool{false, true} {
		t.Run(fmt.Sprint(unreadable), func(t *testing.T) {
			c := mcpTestCodec(t, agent.Spec{Dir: dir, TrustFiles: []string{".mcp.json"}}).(*codec)
			c.Open()
			now := time.Now()
			screen := mcpScreen(t, "2.1.341", "trust_mcp_one")
			a := showMCP(c, screen, &now)
			if keysOf(a) != "up" {
				t.Fatalf("first move %+v", a)
			}
			if unreadable {
				a = c.Decode(agent.Screen, []byte("\x1b[999z")) // unsupported terminal sequence
				for range 4 {
					now = now.Add(time.Second)
					a = merge(a, c.Tick(now))
				}
			} else {
				// A different real screen after an MCP move is not a folder-trust
				// prompt to answer again, nor an acknowledgement of that move.
				b := readScreen(t, "testdata/2.1.322/trust/terminal.raw")
				replacement, ok := renderScreen(b)
				if !ok {
					t.Fatal("capture cannot render")
				}
				a = showMCP(c, replacement, &now)
			}
			if len(a.Keys) != 0 || len(a.Events) != 1 || a.Events[0].Reason != agent.BlockedAtStart {
				t.Fatalf("unexpected screen %+v", a)
			}
		})
	}
}
