package reportturn

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/host"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "report-test-role" {
		switch os.Args[2] {
		case "host":
			if RunHost(os.Args[3]) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "short-host":
			if runHost(os.Args[3], 300*time.Millisecond) != nil {
				os.Exit(1)
			}
			os.Exit(0)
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
	_, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request")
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
	_, err := Run(ctx, t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request")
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
	text, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "untrusted request data")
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
	_, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request")
	if err == nil || a.inputs.Load() != 0 {
		t.Fatalf("err=%v inputs=%d", err, a.inputs.Load())
	}
}

func TestSummaryTurnRefusesFailedFinalText(t *testing.T) {
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "report-test-role", "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, _ := fake.New(b)
	a := &summaryAdapter{Adapter: ad, script: "reply partial\nfail crashed"}
	text, err := Run(context.Background(), t.TempDir(), host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, fake.Name, a, "", "", "request")
	if err == nil || text != "" {
		t.Fatalf("failed summary accepted: %q %v", text, err)
	}
}
