//go:build desktopfirstturn

package main

// This tagged test is compiled only in the disposable exact-source desktop
// companion. Ordinary main does not yet contain the desktop implementation.
import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/nativehttp"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/version"
	"github.com/yousan/hataori/internal/wire"
)

const firstLocalAgent1194 = "first-local-fixture"

func hostedFirstLocal1194() bool {
	return runtime.GOOS == "darwin" && os.Getuid() != 0 && os.Getuid() == os.Geteuid() &&
		os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("RUNNER_ENVIRONMENT") == "github-hosted" &&
		os.Getenv("HATAORI_FIRST_LOCAL_1194") == "1"
}

// No shared TestMain or product dispatch is changed. Only the explicitly
// selected hosted test binary can register this synthetic adapter or child.
func init() {
	if len(os.Args) < 2 {
		return
	}
	if os.Args[1] != "first-local-agent-1194" && (os.Args[1] != "desktop" || os.Getenv("HATAORI_FIRST_LOCAL_1194") != "1") {
		return
	}
	if !hostedFirstLocal1194() {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "first-local-agent-1194":
		if len(os.Args) < 4 {
			os.Exit(2)
		}
		os.Exit(fake.Main(os.Args[3:], &firstLocalInput1194{Reader: os.Stdin, path: os.Args[2]}, os.Stdout, os.Stderr))
	case "desktop":
		if agent.Register(firstLocalAgent1194, newFirstLocalAdapter1194) != nil {
			os.Exit(2)
		}
		os.Exit(desktopMain(context.Background(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
}

// The producer, rather than the pure codec, creates the advertised file only
// after it receives input. This models the captured SessionStart dependency;
// it is a synthetic fake-agent fixture, not a new Claude capture or invocation.
type firstLocalInput1194 struct {
	io.Reader
	path string
	once sync.Once
	err  error
}

func (r *firstLocalInput1194) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.once.Do(func() {
			if filepath.Base(r.path) != "first-input-received.jsonl" || !filepath.IsAbs(r.path) {
				r.err = errors.New("invalid isolated input receipt")
				return
			}
			f, e := os.OpenFile(r.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if e != nil {
				r.err = e
				return
			}
			r.err = f.Close()
		})
		if r.err != nil {
			return 0, r.err
		}
	}
	return n, err
}

type firstLocalAdapter1194 struct {
	agent.Adapter
	blockedPath string
}

func newFirstLocalAdapter1194(data []byte) (agent.Adapter, error) {
	a, err := fake.New(data)
	var extra struct{ BlockedPath string }
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &extra); err != nil {
		return nil, err
	}
	return firstLocalAdapter1194{Adapter: a, blockedPath: extra.BlockedPath}, nil
}

func (a firstLocalAdapter1194) Launch(s agent.Spec) (agent.Launch, error) {
	l, err := a.Adapter.Launch(s)
	if err == nil {
		if len(l.Argv) < 2 {
			return agent.Launch{}, errors.New("invalid isolated fake command")
		}
		l.Argv = append([]string{l.Argv[0], "first-local-agent-1194", filepath.Join(s.StateDir, "first-input-received.jsonl")}, l.Argv[2:]...)
		l.Env = append(l.Env, "GITHUB_ACTIONS=true", "RUNNER_ENVIRONMENT=github-hosted", "HATAORI_FIRST_LOCAL_1194=1",
			"HOME="+os.Getenv("HOME"), "TMPDIR="+os.Getenv("TMPDIR"), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	}
	return l, err
}

func (a firstLocalAdapter1194) NewCodec(s agent.Spec) agent.Codec {
	path := filepath.Join(s.StateDir, "first-input-received.jsonl")
	if a.blockedPath != "" {
		path = a.blockedPath // a fixture-owned directory is an unreadable file
	}
	return firstLocalCodec1194{Codec: a.Adapter.NewCodec(s), path: path}
}

type firstLocalCodec1194 struct {
	agent.Codec
	path string
}

func (c firstLocalCodec1194) Decode(src agent.Source, line []byte) agent.Actions {
	a := c.Codec.Decode(src, line)
	for _, event := range a.Events {
		if event.Kind == agent.SessionReady {
			a.Follow = append(a.Follow, c.path)
		}
	}
	return a
}

func TestDesktopFirstLocal1194(t *testing.T) {
	if !hostedFirstLocal1194() {
		t.Skip("explicit disposable macOS companion fixture only")
	}
	ctx := context.Background()
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(canonical, "default")
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("fixture must begin without a default root")
	}
	resources := firstLocalResources1194(t)
	if _, err := desktopPrepare(ctx, root, resources); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, instance.ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := desktopLocalConfig()
	if err != nil || !bytes.Equal(data, expected) {
		t.Fatal("fresh configuration is not the product local default", err)
	}
	state, err := desktopstate.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if _, err := state.ReadLogin(ctx); err == nil {
		t.Fatal("opening the window registered login startup")
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var prior int
	err = st.DB.QueryRow(`SELECT count(*) FROM threads`).Scan(&prior)
	st.Close()
	if err != nil || prior != 0 {
		t.Fatal("fresh fixture has a prior task", err)
	}
	// The only dependency injection is a named test adapter. No provider,
	// fakechat, Discord, repository, saved task or user login is introduced.
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(canonical, "agent-receipts")
	if err := os.Mkdir(record, 0o700); err != nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "fake"}, Hataori: os.Args[0], Record: record, Env: []string{"PATH=/usr/bin:/bin"}})
	var adapter map[string]any
	if err := json.Unmarshal(settings, &adapter); err != nil {
		t.Fatal(err)
	}
	blockedPath := ""
	if os.Getenv("FIRST_LOCAL_MODE") == "blocked" {
		blockedPath = filepath.Join(canonical, "blocked-source")
		if err := os.Mkdir(blockedPath, 0o700); err != nil {
			t.Fatal(err)
		}
		adapter["BlockedPath"] = blockedPath
	}
	cfg["agent"], cfg["adapters"] = firstLocalAgent1194, map[string]any{firstLocalAgent1194: adapter}
	data, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var cancel context.CancelFunc
	var done chan error
	start := func() {
		var launch context.Context
		launch, cancel = context.WithCancel(ctx)
		done = make(chan error, 1)
		go func() { done <- desktopLauncher(launch, root, state) }()
	}
	stop := func() {
		if cancel == nil {
			return
		}
		cancel()
		cancel = nil
		select {
		case err := <-done:
			if err != nil {
				t.Error("owned launcher join refused")
			}
		case <-time.After(35 * time.Second):
			t.Fatal("owned launcher did not join")
		}
	}
	var id control.ThreadID
	defer func() {
		// Only after all observations, preserve the synthetic unreadable
		// directory under a new name and replace its exact fixture-owned
		// pathname with an empty readable file. The negative-control runner
		// can then take readiness and use the ordinary CloseThread route;
		// this is cleanup, never acceptance or repair of the failed case.
		if blockedPath != "" {
			if err := os.Rename(blockedPath, blockedPath+".retained"); err != nil {
				t.Error("synthetic cleanup source preservation refused")
			} else if f, err := os.OpenFile(blockedPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
				t.Error("synthetic cleanup source unblock refused")
			} else if err := f.Close(); err != nil {
				t.Error("synthetic cleanup source close refused")
			} else {
				fmt.Println("FIRST_LOCAL_CLEANUP_1194: test-only-source-unblocked-after-observation")
			}
		}
		closed := id == 0
		if id != 0 {
			c, err := wire.Dial(root)
			if err != nil {
				t.Error("owned cleanup control connection refused")
			} else {
				cleanup, end := context.WithTimeout(ctx, 10*time.Second)
				for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
					if err := c.Stop(cleanup, id, 0); err != nil {
						t.Error("owned session interrupt refused")
						break
					}
					if c.CloseThread(cleanup, id) == nil {
						closed = true
						break
					}
				}
				end()
				c.Close()
			}
		}
		if !closed {
			t.Error("owned session did not close")
		}
		stop()
		if closed && !t.Failed() {
			fmt.Println("FIRST_LOCAL_CLEANUP_1194: owned-session-closed; launcher-joined")
		}
	}()
	emit := func(name string, fields map[string]any) {
		fields["event"] = name
		b, _ := json.Marshal(fields)
		fmt.Println("FIRST_LOCAL_1194 " + string(b))
	}
	ready := func() nativehttp.Config {
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			inspect, end := context.WithTimeout(ctx, time.Second)
			b, err := nativehttp.Inspect(inspect, root, version.String())
			end()
			if err == nil {
				return b
			}
		}
		t.Fatal("private fixture did not become ready")
		return nativehttp.Config{}
	}
	start()
	emit("ready", map[string]any{"binding": ready(), "fresh_default": true, "prior_threads": prior, "fake_adapter_injection": true})
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 1024), 96<<10)
	for scan.Scan() {
		line := scan.Text()
		if raw, ok := strings.CutPrefix(line, "desktop "); ok {
			request, err := base64.StdEncoding.DecodeString(raw)
			if err != nil || len(request) > 64<<10 {
				t.Fatal("invalid isolated desktop request")
			}
			var out bytes.Buffer
			err = desktopTaskRequestMain(ctx, root, bytes.NewReader(request), &out, func(root string) (control.API, func(), error) {
				c, e := wire.Dial(root)
				return c, func() {
					if c != nil {
						c.Close()
					}
				}, e
			}, func() bool { return true }) // this test explicitly supplies a fake agent
			if err != nil {
				t.Fatal("scratch desktop request refused")
			}
			var reply map[string]any
			if json.Unmarshal(out.Bytes(), &reply) != nil {
				t.Fatal("invalid scratch desktop reply")
			}
			var draft desktopDraft
			if state.LocalRecord(ctx, "draft", &draft) != nil {
				t.Fatal("scratch draft missing")
			}
			id = draft.Thread
			emit("desktop", map[string]any{"reply": reply})
			continue
		}
		switch line {
		case "restart":
			stop()
			start()
			emit("restarted", map[string]any{"binding": ready()})
		case "verify":
			emit("verified", firstLocalVerify1194(t, root, state, record, id))
		case "finish":
			return
		default:
			t.Fatal("unexpected private fixture command")
		}
	}
	if scan.Err() != nil {
		t.Fatal("private fixture input failed")
	}
}

func firstLocalResources1194(t *testing.T) string {
	t.Helper()
	resources := t.TempDir()
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	manifest := desktopstate.Manifest{Format: 1, Version: version.Version, Commit: strings.TrimPrefix(version.Version, "0.0.0-dev."), Platform: "darwin", Arch: arch, Schema: store.SchemaVersion(), ControlProtocol: wire.Version, HostCapability: host.InputBatchVersion, Files: map[string]string{}}
	for name, source := range map[string]string{"hataori": os.Args[0], "hataori-desktop-transport": os.Getenv("FIRST_LOCAL_TRANSPORT")} {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(resources, name), data, 0o700); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		manifest.Files[name] = hex.EncodeToString(digest[:])
	}
	data, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(resources, "desktop-manifest.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return resources
}

// Read only this fixture's recorded request, workspace and event counters.
// Never print start receipts: the fake also records its allowlisted environment.
func firstLocalVerify1194(t *testing.T, root string, state *desktopstate.State, record string, id control.ThreadID) map[string]any {
	t.Helper()
	ctx := context.Background()
	var draft desktopDraft
	if err := state.LocalRecord(ctx, "draft", &draft); err != nil || id == 0 || draft.Thread != id || draft.Attempt == "" || draft.Repository != "" || draft.Folder != "" {
		t.Fatal("accepted URL-free draft was not retained", err)
	}
	var workspace desktopstate.LocalWorkspace
	if err := state.LocalRecord(ctx, "workspace:"+draft.Attempt, &workspace); err != nil || workspace.External || workspace.Verify() != nil {
		t.Fatal("owned local workspace identity was lost", err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	counts := map[string]int{}
	queries := map[string]string{
		"threads": `SELECT count(*) FROM threads`,
		"inputs":  `SELECT count(*) FROM events WHERE kind='input'`,
		"turns":   `SELECT count(*) FROM turns`,
		"ended":   `SELECT count(*) FROM turns WHERE ended_at IS NOT NULL`,
		"outbox":  `SELECT count(*) FROM chat_outbox`,
	}
	for name, query := range queries {
		var count int
		if err := st.DB.QueryRow(query).Scan(&count); err != nil {
			t.Fatal(err)
		}
		counts[name] = count
	}
	var kinds []string
	rows, err := st.DB.Query(`SELECT kind FROM events ORDER BY pos LIMIT 65`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(kinds) > 64 {
		t.Fatal("bounded fixture event log refused", err)
	}
	files, err := filepath.Glob(filepath.Join(record, "inputs-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	inputs := 0
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil || len(data) > 4096 {
			t.Fatal("bounded agent receipt refused", err)
		}
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
			if len(line) == 0 {
				continue
			}
			var value struct{ Text, By string }
			if json.Unmarshal(line, &value) != nil || value.Text != draft.Text || value.By != "caller" {
				t.Fatal("agent received an unexpected request")
			}
			inputs++
		}
	}
	digest := sha256.Sum256([]byte(draft.Text))
	return map[string]any{"thread": id, "attempt": draft.Attempt, "request_sha256": hex.EncodeToString(digest[:]), "agent_inputs": inputs, "counts": counts, "events": kinds}
}
