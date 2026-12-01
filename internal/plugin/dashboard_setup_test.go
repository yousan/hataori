package plugin

import (
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestDashboardSetupIsNeverGrantedToPlugins(t *testing.T) {
	for _, inManifest := range []bool{false, true} {
		body := manifest
		config := `[` + entry + `, "operations":["DashboardSetup"]}]`
		if inManifest {
			body = strings.Replace(manifest, `"Threads",`, `"Threads", "DashboardSetup",`, 1)
			config = `[` + entry + `}]`
		}
		path := newPlugin(t, body)
		if _, err := Load(entries(t, config, path), scopes); err == nil || !strings.Contains(err.Error(), `"DashboardSetup" is never`) {
			t.Fatal("plugin manifest/config acquired owner setup authority")
		}
	}
	// An injected Grant cannot turn the non-bearer operation name into a
	// capability, even when its plugin identity resolves to the owner.
	caller := (Grant{ID: "owner-fixture", Operations: []string{"DashboardSetup"}}).Caller()
	if caller.May.Has(control.OpSetup) || caller.May.Has(control.OpDashboardRequest) || caller.May.Has(control.OpDashboardDecision) || slices.Contains(caller.Limit.Operations, "DashboardSetup") {
		t.Fatal("forged plugin grant acquired owner setup")
	}
}
