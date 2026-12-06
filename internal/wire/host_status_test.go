package wire

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

type hostStatusFixture struct {
	control.API
	calls  int
	status control.HostStatus
}

func (a *hostStatusFixture) HostStatus(context.Context) (control.HostStatus, error) {
	a.calls++
	return a.status, nil
}

func TestHostStatusWireRejectsArgumentsBeforeRead(t *testing.T) {
	api := &hostStatusFixture{}
	for _, raw := range []string{`{"root":"/"}`, `{"scope":"other"}`, `{"host":"remote"}`, `{"command":"touch marker"}`, `{"path":null}`, `[]`, `"cmd"`, `1`} {
		_, err := call(context.Background(), api, request{Op: "HostStatus", Args: json.RawMessage(raw)})
		if err == nil || api.calls != 0 {
			t.Fatalf("accepted %s or read the source: %v, %d", raw, err, api.calls)
		}
	}
	for _, raw := range []string{`{}`, `null`} {
		if _, err := call(context.Background(), api, request{Op: "HostStatus", Args: json.RawMessage(raw)}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHostStatusWireTokenBinding(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	owner := (&core.Core{}).As(control.Caller{})
	srv := serve(t, root, owner)
	defer srv.Close()
	api := &hostStatusFixture{status: control.HostStatus{ObservedAt: exampleTime, Load1: new(0.0), CPUs: new(8)}}
	token, err := srv.Issue(api)
	if err != nil {
		t.Fatal(err)
	}
	client, err := DialToken(root, token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	got, err := client.HostStatus(context.Background())
	if err != nil || !reflect.DeepEqual(got, api.status) {
		t.Fatalf("%+v %v", got, err)
	}
	if got.Load1 == nil || *got.Load1 != 0 || got.MemoryAvailableBytes != nil {
		t.Fatal("lost zero/unknown distinction")
	}
	ordinary, err := Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ordinary.Close()
	if _, err := ordinary.HostStatus(context.Background()); !errors.Is(err, control.ErrNotSupported) {
		t.Fatal(err)
	}
	pluginToken, err := srv.Issue((&core.Core{}).As(control.Caller{From: "plugin:test", May: control.OpRead}))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := DialToken(root, pluginToken)
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()
	if _, err := plugin.HostStatus(context.Background()); !errors.Is(err, control.ErrNotSupported) {
		t.Fatal(err)
	}
	srv.Revoke(token)
	if _, err := client.HostStatus(context.Background()); err == nil {
		t.Fatal("revoked token still reads")
	}
	if _, err := DialToken(root, token); err == nil {
		t.Fatal("revoked token reconnected")
	}
	if api.calls != 1 {
		t.Fatalf("unauthorized calls reached collector: %d", api.calls)
	}
}
