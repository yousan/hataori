package plugin

import (
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestHostStatusIsNeverGrantedToPlugins(t *testing.T) {
	for _, inManifest := range []bool{false, true} {
		name := "config"
		if inManifest {
			name = "manifest"
		}
		t.Run(name, func(t *testing.T) {
			body := manifest
			config := `[` + entry + `, "operations":["HostStatus"]}]`
			if inManifest {
				body = strings.Replace(manifest, `"Threads",`, `"Threads", "HostStatus",`, 1)
				config = `[` + entry + `}]`
			}
			path := newPlugin(t, body)
			if _, err := Load(entries(t, config, path), scopes); err == nil || !strings.Contains(err.Error(), `"HostStatus" is never`) {
				t.Fatalf("plugin %s must refuse host status: %v", name, err)
			}
		})
	}
	// A forged grant must omit the operation even when ordinary reads are granted.
	for _, ops := range [][]string{{"HostStatus"}, {"Threads", "HostStatus"}} {
		caller := (Grant{ID: "forged", Scopes: []string{"c1"}, Operations: ops}).Caller()
		want := control.Ops(0)
		if slices.Contains(ops, "Threads") {
			want = control.OpRead
		}
		if caller.May != want || caller.Limit == nil || slices.Contains(caller.Limit.Operations, "HostStatus") {
			t.Fatalf("forged grant acquired host status: %+v", caller)
		}
		if slices.Contains(ops, "Threads") && !slices.Contains(caller.Limit.Operations, "Threads") {
			t.Fatal("ordinary read grant was lost")
		}
	}
}
