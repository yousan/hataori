package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

func fakeHostSource(t *testing.T, loads, memory string, disk uint64) hostStatusSource {
	t.Helper()
	return hostStatusSource{
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/loadavg":
				return []byte(loads), nil
			case "/proc/meminfo":
				return []byte(memory), nil
			default:
				t.Fatalf("unexpected host file %q", path)
				return nil, fs.ErrNotExist
			}
		},
		disk: func(root string) (uint64, error) {
			if root != "configured-root" {
				t.Fatalf("disk source read %q, want the configured root", root)
			}
			return disk, nil
		},
		cpus: func() int { return 8 },
	}
}

func TestHostStatusFakeSources(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 123, time.FixedZone("offset", 3600))
	source := fakeHostSource(t, "1.25 2.50 3.75 1/234 567\n", "MemTotal: 8192 kB\nMemFree: 512 kB\nMemAvailable: 4096 kB\n", 16384)
	got := collectHostStatus("configured-root", now, source)
	want := control.HostStatus{ObservedAt: now.UTC(), Load1: new(1.25), Load5: new(2.5), Load15: new(3.75), CPUs: new(8),
		MemoryAvailableBytes: new(uint64(4096 * 1024)), MemoryTotalBytes: new(uint64(8192 * 1024)), DiskAvailableBytes: new(uint64(16384))}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observation = %s, want %s", hostStatusText(got), hostStatusText(want))
	}
	for _, tc := range []struct{ name, loads, memory string }{
		{"missing", "", "MemFree: 99 kB\n"},
		{"malformed", "x -1 NaN", "MemAvailable: -1 kB\nMemTotal: x kB\n"},
		{"overflow", "+Inf -Inf 1e999", "MemAvailable: 18446744073709551615 kB\nMemTotal: 18446744073709551616 kB\n"},
		{"units", "", "MemAvailable: 3 MB\nMemTotal: 3\n"},
		{"duplicate", "", "MemAvailable: 3 kB\nMemAvailable: 4 kB\nMemTotal: 1 kB\nMemTotal: 2 kB\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeHostSource(t, tc.loads, tc.memory, 0)
			s.cpus = func() int { return 0 }
			s.disk = func(string) (uint64, error) { return 999, fs.ErrPermission }
			r := collectHostStatus("configured-root", now, s)
			if !reflect.DeepEqual(r, control.HostStatus{ObservedAt: now.UTC()}) || strings.Count(hostStatusText(r), "unknown") != 7 {
				t.Fatal(hostStatusText(r))
			}
		})
	}
	t.Run("partial and measured zero", func(t *testing.T) {
		s := fakeHostSource(t, "0 invalid 3", "MemFree: 5 kB\nMemTotal: 8 kB\n", 0)
		r := collectHostStatus("configured-root", now, s)
		if r.Load1 == nil || *r.Load1 != 0 || r.Load5 != nil || r.Load15 == nil || *r.Load15 != 3 ||
			r.MemoryAvailableBytes != nil || r.MemoryTotalBytes == nil || *r.MemoryTotalBytes != 8192 || r.DiskAvailableBytes == nil || *r.DiskAvailableBytes != 0 {
			t.Fatal(hostStatusText(r))
		}
	})
	t.Run("unreadable sources and no root fallback", func(t *testing.T) {
		s := source
		s.readFile = func(string) ([]byte, error) { return []byte("0 0 0"), fs.ErrPermission }
		s.disk = func(string) (uint64, error) { t.Fatal("empty root must not fall back to cwd"); return 0, nil }
		r := collectHostStatus("", now, s)
		if r.Load1 != nil || r.Load5 != nil || r.Load15 != nil || r.MemoryAvailableBytes != nil || r.MemoryTotalBytes != nil || r.DiskAvailableBytes != nil {
			t.Fatal(hostStatusText(r))
		}
	})
}

type hostStatusFakeAPI struct {
	control.API
	status control.HostStatus
	calls  int
	scopes []control.ScopeInfo
	err    error
}

func (a *hostStatusFakeAPI) HostStatus(context.Context) (control.HostStatus, error) {
	a.calls++
	return a.status, a.err
}
func (a *hostStatusFakeAPI) Scopes(context.Context) ([]control.ScopeInfo, error) {
	return a.scopes, a.err
}

func TestHostStatusMCPListAndCall(t *testing.T) {
	source := fakeHostSource(t, "1 5 15", "MemAvailable: 4 kB\nMemTotal: 8 kB", 16)
	api := &hostStatusFakeAPI{status: collectHostStatus("configured-root", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), source)}
	dials := 0
	m := &MCP{Dial: func() (control.API, error) { dials++; return api, nil }}
	request := func(method string, params any) map[string]any {
		t.Helper()
		b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := m.Serve(context.Background(), bytes.NewReader(append(b, '\n')), &out); err != nil {
			t.Fatal(err)
		}
		var response struct{ Result map[string]any }
		if err := json.Unmarshal(out.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Result
	}
	list := request("tools/list", nil)
	if !slices.Contains(toolNames(t, list), ToolHostStatus) || dials != 0 {
		t.Fatal(list)
	}
	for _, item := range list["tools"].([]any) {
		tool := item.(map[string]any)
		if tool["name"] == ToolHostStatus {
			schema := tool["inputSchema"].(map[string]any)
			if schema["type"] != "object" || schema["additionalProperties"] != false || len(schema["properties"].(map[string]any)) != 0 {
				t.Fatal(schema)
			}
		}
	}
	for _, raw := range []string{`{"path":"/"}`, `{"root":"elsewhere"}`, `{"host":"remote"}`, `{"command":"touch marker"}`, `{"number":7}`, `null`, `[]`, `"command"`, `{"path":null}`} {
		t.Run(raw, func(t *testing.T) {
			answer := request("tools/call", map[string]any{"name": ToolHostStatus, "arguments": json.RawMessage(raw)})
			if answer["isError"] != true || api.calls != 0 || dials != 0 {
				t.Fatalf("accepted input or reached source: %v", answer)
			}
		})
	}
	for _, args := range []map[string]any{{"name": ToolHostStatus}, {"name": ToolHostStatus, "arguments": map[string]any{}}} {
		answer := request("tools/call", args)
		if answer["isError"] == true {
			t.Fatal(answer)
		}
		text := answer["content"].([]any)[0].(map[string]any)["text"].(string)
		for _, want := range []string{"2026-01-02T03:04:05Z", "UTC, RFC3339", "absolute tasks", "1 minute 1", "5 minutes 5", "15 minutes 15", "8 CPUs", "4096 bytes", "8192 bytes", "16 bytes", "configured hataori root"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
	}
	api.err = control.ErrForbidden
	if result := request("tools/call", map[string]any{"name": ToolHostStatus}); result["isError"] != true {
		t.Fatal(result)
	}
	if strings.Count(Instructions, "host_status") != 1 || strings.Count(Layer, "host_status") != 1 {
		t.Fatal("instructions must mention the tool once")
	}
}

func TestHostStatusBoundLiveThread(t *testing.T) {
	s, _ := layerSessions(t, &bytes.Buffer{})
	source := fakeHostSource(t, "1 2 3", "", 4)
	calls := 0
	source.disk = func(root string) (uint64, error) {
		calls++
		if root != "configured-root" {
			t.Fatal(root)
		}
		return 4, nil
	}
	base := &hostStatusFakeAPI{scopes: []control.ScopeInfo{{Key: "c1"}}}
	api := &hostStatusAPI{API: base, scope: "c1", thread: 7, root: "configured-root", source: &source, store: s.Core.Store}
	exec(t, s.Core, `INSERT INTO threads(id, scope, key, started_by, state, kind, created_at, updated_at) VALUES(7, 'c1', 'k', 'p', 'idle', 'supervisor', 0, 0)`)
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation, control.KindLookup} {
		exec(t, s.Core, fmt.Sprintf(`UPDATE threads SET kind = '%s' WHERE id = 7`, kind))
		before := time.Now()
		r, err := api.HostStatus(context.Background())
		if err != nil || r.ObservedAt.Before(before) || r.ObservedAt.After(time.Now()) || r.DiskAvailableBytes == nil {
			t.Fatalf("%+v %v", r, err)
		}
	}
	for _, change := range []string{
		`kind = 'ordinary'`, `kind = 'supervisor', state = 'closed'`, `kind = 'conversation', state = 'removed'`,
		`kind = 'supervisor', state = 'idle', scope = 'other'`,
	} {
		exec(t, s.Core, `UPDATE threads SET `+change+` WHERE id = 7`)
		if _, err := api.HostStatus(context.Background()); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("accepted %s: %v", change, err)
		}
	}
	exec(t, s.Core, `UPDATE threads SET scope = 'c1', kind = 'supervisor', state = 'idle' WHERE id = 7`)
	base.scopes = nil
	if _, err := api.HostStatus(context.Background()); !errors.Is(err, control.ErrForbidden) {
		t.Fatal(err)
	}
	base.err = control.ErrForbidden
	if _, err := api.HostStatus(context.Background()); !errors.Is(err, control.ErrForbidden) {
		t.Fatal(err)
	}
	base.err = nil
	base.scopes = []control.ScopeInfo{{Key: "c1"}}
	api.thread = 8
	if _, err := api.HostStatus(context.Background()); !errors.Is(err, control.ErrForbidden) {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("refused calls collected metrics: %d", calls)
	}
}

// The collector and MCP handler must stay in-process. Pin their dependencies
// as well as exercising fixed OS sources so an exec-based fallback is caught.
func TestHostStatusRunsNoExternalCommand(t *testing.T) {
	allowed := []string{"context", "fmt", "math", "strconv", "strings", "time", "errors", "io", "os", "runtime", "bytes", "encoding/json", "golang.org/x/sys/unix", "github.com/yousan/hataori/internal/control", "github.com/yousan/hataori/internal/store", "database/sql", "slices"}
	files, err := filepath.Glob("*host_status*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && slices.Contains([]string{"StartProcess", "ForkExec", "Exec", "Command", "CommandContext"}, sel.Sel.Name) {
				t.Fatalf("host status must not execute commands: %s uses %s", name, sel.Sel.Name)
			}
			return true
		})
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if !slices.Contains(allowed, path) {
				t.Fatalf("host status dependency must not execute commands: %s imports %s", name, path)
			}
		}
	}
	// No CLI fallback can be found while the production collector runs.
	t.Setenv("PATH", t.TempDir())
	_ = collectHostStatus("configured-root", time.Now(), fakeHostSource(t, "1 2 3", "MemAvailable: 4 kB", 16))
}

type hostStatusNoRunner struct {
	core.Runner
	t *testing.T
}

func (r hostStatusNoRunner) Device(context.Context, int64) string {
	r.t.Error("host status must not query a session terminal or execute its command")
	return ""
}

func TestHostStatusSessionsBindRootAndAutonomy(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	s.Root = "configured-root"
	s.Core.Log = s.Log
	s.Core.Runner = hostStatusNoRunner{t: t}
	s.Core.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	svThread(t, s.Core)
	source := fakeHostSource(t, "1 2 3", "", math.MaxUint64)
	s.hostSource = &source
	for _, mode := range []string{Watch, Propose, Act} {
		api, ok := s.APIOf("c1", 1, mode).(*hostStatusAPI)
		if !ok || api.root != "configured-root" || api.source != &source || api.scope != "c1" || api.thread != 1 {
			t.Fatalf("%s lost its binding: %#v", mode, api)
		}
		// The read wrapper is outside autonomy wrappers, so watch also reads.
		if _, err := api.HostStatus(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	bound := s.API("c1", 1)
	delete(s.Core.Scopes, "c1")
	if _, err := bound.HostStatus(context.Background()); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("removed scope still reads: %v", err)
	}
	if _, ok := s.API("missing", 7).(*hostStatusAPI); ok {
		t.Fatal("unconfigured scope received host access")
	}
	for _, caller := range []control.Caller{{}, {From: "plugin:test", May: control.OpRead, Scopes: []string{"c1"}}} {
		if _, err := s.Core.As(caller).HostStatus(context.Background()); !errors.Is(err, control.ErrNotSupported) {
			t.Fatal(err)
		}
	}
}
