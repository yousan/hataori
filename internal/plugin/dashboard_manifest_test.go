package plugin

import (
	"path/filepath"
	"strings"
	"testing"
)

const dashboardManifest = `{"id":"metrics","version":"1","protocol":"4.6","dashboard_views":[{"id":"status","title":{"en":"Status","ja":"状態"},"audience":"owner","metrics":[{"id":"cpu_percent","title":{"en":"CPU","ja":"CPU"}}]}]}`

func TestDashboardManifestAndExplicitGrant(t *testing.T) {
	path := newPlugin(t, dashboardManifest)
	m, err := ReadManifest(filepath.Join(filepath.Dir(path), ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.DashboardViews) != 1 || m.DashboardViews[0].Plugin != "metrics" || m.DashboardViews[0].Title.JA != "状態" {
		t.Fatalf("views: %+v", m.DashboardViews)
	}
	for _, tc := range []struct {
		grant string
		count int
	}{{"", 0}, {`,"dashboard_views":[]`, 0}, {`,"dashboard_views":["status"]`, 1}} {
		cfg := `[{"id":"metrics","path":"PATH","external":true,"token_file":"metrics-token","scopes":["c1"]` + tc.grant + `}]`
		gs, err := Load(entries(t, cfg, path), scopes)
		if err != nil {
			t.Fatal(err)
		}
		if len(gs[0].DashboardViews) != tc.count {
			t.Fatalf("grant %s: %+v", tc.grant, gs[0].DashboardViews)
		}
		caller := gs[0].Caller()
		if !caller.NoText || caller.May != 0 || len(caller.Limit.Operations) != 0 {
			t.Fatalf("a view widened existing authority: %+v", caller)
		}
	}
	bad := `[{"id":"metrics","path":"PATH","external":true,"token_file":"metrics-token","scopes":["c1"],"dashboard_views":["other"]}]`
	if _, err := Load(entries(t, bad, path), scopes); err == nil {
		t.Fatal("grant widened the manifest")
	}
}

func TestDashboardManifestRejectsUnsafeDeclarations(t *testing.T) {
	for _, tc := range []struct{ old, replacement string }{
		{`"audience":"owner"`, `"audience":"member"`},
		{`"en":"Status"`, `"en":""`},
		{`"ja":"状態"`, `"xx":"状態"`},
		{`"en":"Status"`, `"en":"Status\nscript"`},
		{`"id":"status"`, `"id":"../status"`},
		{`"id":"cpu_percent"`, `"id":"sum(cpu)"`},
		{`"audience":"owner"`, `"audience":"owner","html":"<script>"`},
		{`"id":"status"`, `"plugin":"other","id":"status"`},
	} {
		p := newPlugin(t, strings.Replace(dashboardManifest, tc.old, tc.replacement, 1))
		if _, err := ReadManifest(filepath.Join(filepath.Dir(p), ManifestFile)); err == nil {
			t.Fatalf("accepted %s", tc.replacement)
		}
	}
}

func TestPluginViewsCannotBecomePluginOperations(t *testing.T) {
	for _, name := range []string{"PluginViews", "PluginView"} {
		body := strings.Replace(dashboardManifest, `"dashboard_views":`, `"operations":["`+name+`"],"dashboard_views":`, 1)
		p := newPlugin(t, body)
		if _, err := ReadManifest(filepath.Join(filepath.Dir(p), ManifestFile)); err == nil || !strings.Contains(err.Error(), "never given") {
			t.Fatal("plugin acquired owner view operation")
		}
	}
}
