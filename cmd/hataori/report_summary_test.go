package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
)

type reportTestAdapter struct {
	agent.Adapter
	calls *atomic.Int32
}

func (a reportTestAdapter) NewCodec(s agent.Spec) agent.Codec {
	return reportTestCodec{Codec: a.Adapter.NewCodec(s), calls: a.calls}
}

type reportTestCodec struct {
	agent.Codec
	calls *atomic.Int32
}

func (c reportTestCodec) Input(in agent.Input) (agent.Actions, error) {
	c.calls.Add(1)
	in.Text = "reply /fixture/private/file https://fixture.invalid person@fixture.invalid 192.0.2.1 12345678901234567 fixture_secret_abcdefghijklmnopqrstuvwxyz"
	return c.Codec.Input(in)
}

func TestReportCommandSummaryExplicitAndSeparate(t *testing.T) {
	t.Parallel()
	const name = "report-test-agent"
	var calls atomic.Int32
	if err := agent.Register(name, func(raw []byte) (agent.Adapter, error) {
		a, err := fake.New(raw)
		if err != nil {
			return nil, err
		}
		return reportTestAdapter{Adapter: a, calls: &calls}, nil
	}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, dir := range []string{"state", "config"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'scope','failure','owner','failed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'report-test-agent','failed',1,1)`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope','',1,1,'state','{"session":1,"from":"running","to":"failed","reason":"crashed"}')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	cfg := map[string]any{"owner": "owner-fixture", "trigger": "!go", "idle": "1h", "report_offers": false, "adapters": map[string]any{name: fake.Config{Command: []string{os.Args[0], "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}}}}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := instance.ReadConfig(root); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, store.File))
	var out, stderr bytes.Buffer
	if code := run([]string{"report", "1", "--root", root}, &out, &stderr); code != 0 || calls.Load() != 0 {
		t.Fatalf("plain draft: code=%d calls=%d error=%s", code, calls.Load(), &stderr)
	}
	out.Reset()
	stderr.Reset()
	if code := run([]string{"report", "1", "--summary", "--root", root}, &out, &stderr); code != 0 {
		t.Fatalf("summary code=%d error=%s", code, &stderr)
	}
	if calls.Load() != 1 || !strings.Contains(out.String(), "Optional agent summary") || !strings.Contains(stderr.String(), "agent quota") {
		t.Fatalf("calls=%d out=%s err=%s", calls.Load(), &out, &stderr)
	}
	for _, secret := range []string{"/fixture/private/file", "fixture.invalid", "192.0.2.1", "12345678901234567", "fixture_secret_abcdefghijklmnopqrstuvwxyz"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("leaked %q", secret)
		}
	}
	after, _ := os.ReadFile(filepath.Join(root, store.File))
	if !bytes.Equal(before, after) {
		t.Fatal("summary modified original state database")
	}
}
