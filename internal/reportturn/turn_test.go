package reportturn

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

func TestMain(m *testing.M) {
	proctest.EndWithTest()
	if len(os.Args) > 2 && os.Args[1] == "report-test-role" {
		switch os.Args[2] {
		case "host":
			if RunHost(os.Args[3]) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "short-host":
			lifetime := 300 * time.Millisecond
			// The lifetime regression must observe this real role before its
			// independent deadline, even on a heavily loaded test runner.
			if os.Getenv("HATAORI_REPORTTURN_LIFETIME_DIR") != "" {
				lifetime = 2 * time.Minute
			}
			if runHost(os.Args[3], lifetime) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "die":
			os.Exit(1)
		case "fake":
			os.Exit(fake.Main(os.Args[3:], os.Stdin, os.Stdout, os.Stderr))
		}
	}
	os.Exit(m.Run())
}

func TestSummaryHostDeadlineSurvivesCallerAbsence(t *testing.T) {
	dir := t.TempDir()
	_, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"report-test-role", "short-host"}}, dir, host.Spec{Argv: []string{os.Args[0], "report-test-role", "fake"}, Dir: t.TempDir(), Env: []string{"PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop(dir, time.Second, time.Second)
	deadline := time.Now().Add(8 * time.Second)
	for !host.Gone(dir) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !host.Gone(dir) {
		t.Fatal("bounded host did not stop without a caller")
	}
}

type summaryAdapter struct {
	agent.Adapter
	inputs atomic.Int32
	spec   agent.Spec
	script string
	// unknown, when set, is the text of every line the codec does not know:
	// a stand-in for agent output the runner logs.
	unknown string
}

func (a *summaryAdapter) Launch(s agent.Spec) (agent.Launch, error) {
	a.spec = s
	return a.Adapter.Launch(s)
}
func (a *summaryAdapter) NewCodec(s agent.Spec) agent.Codec {
	return &summaryCodec{Codec: a.Adapter.NewCodec(s), a: a}
}

type summaryCodec struct {
	agent.Codec
	a *summaryAdapter
}

func (c *summaryCodec) Decode(src agent.Source, line []byte) agent.Actions {
	a := c.Codec.Decode(src, line)
	for i := range a.Events {
		if a.Events[i].Kind == agent.Unknown && c.a.unknown != "" {
			a.Events[i].Text = c.a.unknown
		}
	}
	return a
}

func (c *summaryCodec) Input(in agent.Input) (agent.Actions, error) {
	c.a.inputs.Add(1)
	in.Text = "reply crashed"
	if c.a.script != "" {
		in.Text = c.a.script
	}
	return c.Codec.Input(in)
}

func TestSummaryTurnEndsItsOwnWaitingHost(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, _ := fake.New(b)
	a := &summaryAdapter{Adapter: ad, script: "ask permission"}
	_, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request", nil)
	if err == nil {
		t.Fatal("waiting turn succeeded")
	}
	if !host.Gone(a.spec.StateDir) {
		t.Fatal("owned waiting host remains alive")
	}
}

func TestSummaryTurnCancellationEndsItsOwnHost(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, _ := fake.New(b)
	a := &summaryAdapter{Adapter: ad, script: "deaf 60s"}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := Run(ctx, t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request", nil)
	if err == nil {
		t.Fatal("canceled turn succeeded")
	}
	if ctx.Err() == nil {
		t.Fatal("turn returned before cancellation")
	}
	if a.spec.StateDir != "" {
		if _, ok, _ := host.ReadSpec(a.spec.StateDir); ok && !host.Gone(a.spec.StateDir) {
			t.Fatal("owned canceled host remains alive")
		}
	}
}

func TestSummaryTurnIsSeparateConfinedAndSingle(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, err := fake.New(b)
	if err != nil {
		t.Fatal(err)
	}
	a := &summaryAdapter{Adapter: ad}
	text, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "untrusted request data", nil)
	if err != nil {
		t.Fatal(err)
	}
	if text != "crashed" || a.inputs.Load() != 1 {
		t.Fatalf("text=%q inputs=%d", text, a.inputs.Load())
	}
	if a.spec.Confine == nil || len(a.spec.Confine.MCP) != 0 || a.spec.ResumeID != "" || !strings.HasSuffix(a.spec.Dir, "/work") {
		t.Fatalf("unexpected launch: %+v", a.spec)
	}
}

func TestSummaryTurnRefusesUnconfinedAdapter(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}})
	ad, _ := fake.New(b)
	a := &summaryAdapter{Adapter: ad}
	_, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request", nil)
	if err == nil || a.inputs.Load() != 0 {
		t.Fatalf("err=%v inputs=%d", err, a.inputs.Load())
	}
}

func TestSummaryTurnRefusesFailedFinalText(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, _ := fake.New(b)
	a := &summaryAdapter{Adapter: ad, script: "reply partial\nfail crashed"}
	text, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request", nil)
	if err == nil || text != "" {
		t.Fatalf("failed summary accepted: %q %v", text, err)
	}
}

const (
	promptMarker = "PROMPT-MARKER-7f3a"
	outputMarker = "OUTPUT-MARKER-c91e"
)

// runLogged runs a summary turn of the fake agent with script, a prompt and
// agent output that carry markers, and a buffer-backed logger.
func runLogged(t *testing.T, script string, command ...string) (string, error, string) {
	t.Helper()
	if command == nil {
		command = []string{os.Args[0], "report-test-role", "fake"}
	}
	b, _ := json.Marshal(fake.Config{Command: command, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, err := fake.New(b)
	if err != nil {
		t.Fatal(err)
	}
	a := &summaryAdapter{Adapter: ad, script: script, unknown: "agent said " + outputMarker}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	text, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "summarize "+promptMarker, log)
	return text, err, logs.String()
}

func checkNoContent(t *testing.T, err error, logs string) {
	t.Helper()
	for _, m := range []string{promptMarker, outputMarker} {
		if err != nil && strings.Contains(err.Error(), m) {
			t.Fatalf("error carries %s: %v", m, err)
		}
		if strings.Contains(logs, m) {
			t.Fatalf("log carries %s:\n%s", m, logs)
		}
	}
}

// A failed summary turn's error names its outcome and recorded reason, and
// neither the error nor the runner's log carries the prompt or the output.
func TestSummaryTurnErrorNamesFailedReason(t *testing.T) {
	for _, reason := range []string{"login", "api_error"} {
		t.Run(reason, func(t *testing.T) {
			text, err, logs := runLogged(t, "unknown\nreply "+outputMarker+"\nfail "+reason)
			if err == nil || text != "" {
				t.Fatalf("failed turn accepted: %q %v", text, err)
			}
			if want := "failure/" + reason; !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not name %s", err, want)
			}
			checkNoContent(t, err, logs)
		})
	}
}

// A session that fails without a turn end is named by its state: here its
// agent exits before it starts its session.
func TestSummaryTurnErrorNamesSessionState(t *testing.T) {
	_, err, logs := runLogged(t, "", os.Args[0], "report-test-role", "die")
	if err == nil || !strings.Contains(err.Error(), "session ended failed") {
		t.Fatalf("failed session not named: %v", err)
	}
	checkNoContent(t, err, logs)
}

// The isolated runner logs to the caller's logger, marked as the summary's,
// without the agent output its line about an unknown line would carry.
func TestSummaryTurnRunnerLogsToCaller(t *testing.T) {
	text, err, logs := runLogged(t, "unknown\nreply done")
	if err != nil || text != "done" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if !strings.Contains(logs, "skipped a line the codec does not know") || !strings.Contains(logs, "report=summary") {
		t.Fatalf("runner's line not in the caller's log:\n%s", logs)
	}
	checkNoContent(t, err, logs)
}
