package claudecode

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestCapturedStatusPresentation(t *testing.T) {
	file, err := os.Open("testdata/2.1.335/status-card/claude-todos.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	codec := newTestCodec()
	scan := bufio.NewScanner(file)
	plans, bash := 0, false
	for n := 0; scan.Scan(); n++ {
		for _, e := range codec.Decode(agent.Hook, envelope(string(rune('a'+n)), "", scan.Bytes())).Events {
			if e.Kind == agent.PlanUpdated {
				plans++
				want := "- [x] Inspect\n- [~] Implement\n- [ ] Verify"
				if plans > 2 {
					want = "- [x] Inspect\n- [x] Implement\n- [x] Verify"
				}
				if e.Text != want {
					t.Fatalf("plan %d: %q", plans, e.Text)
				}
			}
			if e.Kind == agent.ToolStarted && e.Tool == "Bash" {
				if e.Summary != "Bash: go test" {
					t.Fatalf("step: %q", e.Summary)
				}
				bash = true
			}
		}
	}
	if scan.Err() != nil || plans != 4 || !bash {
		t.Fatalf("plans=%d bash=%v error=%v", plans, bash, scan.Err())
	}
}

func TestCapturedPlanStaysWithTheRootAgent(t *testing.T) {
	file, err := os.Open("testdata/2.1.335/status-card/claude-todos.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	if !scan.Scan() {
		t.Fatal("missing captured TodoWrite")
	}
	var p payload
	if err := json.Unmarshal(scan.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	// A control derived from the real hook: a child may not replace the
	// root turn's plan, and sensitive argument controls publish no plan.
	for _, child := range []bool{false, true} {
		copy := p
		if child {
			copy.AgentID = "child"
		}
		a := newTestCodec().toolEvents(agent.ToolStarted, copy)
		count := 0
		for _, e := range a.Events {
			if e.Kind == agent.PlanUpdated {
				count++
			}
		}
		if count != 1 && !child || count != 0 && child {
			t.Fatalf("child=%v: %+v", child, a.Events)
		}
	}
	var args map[string]any
	json.Unmarshal(p.ToolInput, &args)
	args["password"] = "redaction-control"
	p.ToolInput, _ = json.Marshal(args)
	for _, e := range newTestCodec().toolEvents(agent.ToolStarted, p).Events {
		if e.Kind == agent.PlanUpdated || strings.Contains(e.Summary, "redaction-control") {
			t.Fatal("sensitive arguments became presentation")
		}
	}
}

func TestCapturedFileStepIsRelativeAndBounded(t *testing.T) {
	raw, err := os.ReadFile("testdata/2.1.327/confine_files_write_inside/hooks/03-PreToolUse.json")
	if err != nil {
		t.Fatal(err)
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if got := toolSummary(p.Cwd, p); got != "Write: a.txt" {
		t.Fatal(got)
	}
	private, err := os.ReadFile("testdata/2.1.322/tools/hooks/03-PreToolUse.json")
	if err != nil {
		t.Fatal(err)
	}
	var hidden payload
	if err := json.Unmarshal(private, &hidden); err != nil {
		t.Fatal(err)
	}
	if got := toolSummary(hidden.Cwd, hidden); got != "Write" {
		t.Fatal("private transcript path became a step:", got)
	}
	// Keep the captured schema and vary only path/tool values as controls.
	for _, name := range []string{"Read", "Edit", "Write", "MultiEdit"} {
		for _, tc := range []struct{ path, want string }{{p.Cwd + "/internal/main.go", name + ": internal/main.go"}, {"../outside", name}, {"/elsewhere/private", name}} {
			p.ToolName = name
			p.ToolInput, _ = json.Marshal(map[string]string{"file_path": tc.path})
			if got := toolSummary(p.Cwd, p); got != tc.want {
				t.Fatalf("%s: %q want %q", name, got, tc.want)
			}
		}
	}
	p.ToolInput, _ = json.Marshal(map[string]string{"file_path": strings.Repeat("x", 8000)})
	if got := toolSummary(p.Cwd, p); len(got) > 180 || strings.Contains(got, "\n") {
		t.Fatalf("unbounded step: %q", got)
	}
}
