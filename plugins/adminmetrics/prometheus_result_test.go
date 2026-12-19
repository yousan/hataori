package adminmetrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fixtures follow the documented query_range response format; they are not
// captures from a live server, which this issue does not require.
func prometheusFixture(t *testing.T, name string) any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "prometheus-range-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

var promRequest = Request{Metric: CPU, From: 1000, To: 1120, Step: 60}

func numbers(s Series) []any {
	var out []any
	for _, p := range s.Points {
		if p.Value != nil {
			out = append(out, *p.Value)
		} else {
			out = append(out, string(p.Status)+"/"+string(p.Reason))
		}
	}
	return out
}

func TestNormalizePrometheusMultipleInstances(t *testing.T) {
	r, err := NormalizePrometheusRange(promRequest, prometheusFixture(t, "success"))
	if err != nil || r.Status != OK || r.Reason != "" || r.Metric != CPU || r.Unit != "percent" || len(r.Series) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	if r.Series[0].Host != "node-a:9100" || r.Series[1].Host != "node-b:9100" {
		t.Fatalf("hosts: %q %q", r.Series[0].Host, r.Series[1].Host)
	}
	if got := numbers(r.Series[0]); !reflect.DeepEqual(got, []any{12.5, 0.0, 40.25}) {
		t.Fatalf("node-a: %v", got)
	}
	if got := numbers(r.Series[1]); !reflect.DeepEqual(got, []any{80.0, 81.5, 82.0}) {
		t.Fatalf("node-b: %v", got)
	}
	if p := r.Series[0].Points[2]; p.At != 1120 {
		t.Fatalf("grid: %+v", p)
	}
	// Each instance is separately selectable.
	q := promRequest
	q.Host = "node-b:9100"
	r, err = NormalizePrometheusRange(q, prometheusFixture(t, "success"))
	if err != nil || len(r.Series) != 1 || r.Series[0].Host != "node-b:9100" || r.Status != OK {
		t.Fatalf("selected: %+v, %v", r, err)
	}
	q.Host = "node-z:9100"
	r, _ = NormalizePrometheusRange(q, prometheusFixture(t, "success"))
	if r.Status != Unavailable || r.Reason != NoSample || len(r.Series) != 0 {
		t.Fatalf("unknown host: %+v", r)
	}
}

func TestNormalizePrometheusMapsRequestedMetric(t *testing.T) {
	for _, m := range []Metric{MemoryUsed, DiskFree, Load} {
		q := promRequest
		q.Metric = m
		r, err := NormalizePrometheusRange(q, prometheusFixture(t, "success"))
		if err != nil || r.Metric != m || r.Unit != unit(m) || r.Status != OK {
			t.Fatalf("%s: %+v, %v", m, r, err)
		}
	}
}

func TestNormalizePrometheusGapsAreNeverZero(t *testing.T) {
	r, err := NormalizePrometheusRange(promRequest, prometheusFixture(t, "gaps"))
	if err != nil || r.Status != Partial || len(r.Series) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	// A missing step is Missing, a NaN sample is unavailable.
	if got := numbers(r.Series[0]); !reflect.DeepEqual(got, []any{1.0, "missing/no_sample", "unavailable/read_failed"}) {
		t.Fatalf("node-a: %v", got)
	}
	for _, p := range r.Series[1].Points {
		if p.Value != nil || p.Status != Missing {
			t.Fatalf("empty series point: %+v", p)
		}
	}
}

func TestNormalizePrometheusUnavailable(t *testing.T) {
	for _, tt := range []struct {
		name   string
		reason Reason
	}{
		{"empty", NoSample},
		{"error", ReadFailed},
		{"vector", ReadFailed},
		{"no-instance", ReadFailed},
		{"duplicate-instance", ReadFailed},
		{"off-grid", ReadFailed},
		{"bad-value", ReadFailed},
		{"numeric-value", ReadFailed},
		{"unordered", ReadFailed},
		{"no-data", ReadFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := NormalizePrometheusRange(promRequest, prometheusFixture(t, tt.name))
			if err != nil || r.Status != Unavailable || r.Reason != tt.reason || len(r.Series) != 0 || r.Series == nil {
				t.Fatalf("%+v, %v", r, err)
			}
			b, _ := json.Marshal(r)
			if strings.Contains(string(b), "secret-token-value") || strings.Contains(string(b), "node-a") {
				t.Fatalf("response copied input text: %s", b)
			}
		})
	}
	// A non-success status fails even when a usable-looking result is attached.
	withError := prometheusFixture(t, "success").(map[string]any)
	withError["status"] = "error"
	if r, _ := NormalizePrometheusRange(promRequest, withError); r.Status != Unavailable || r.Reason != ReadFailed || len(r.Series) != 0 {
		t.Fatalf("error status with data: %+v", r)
	}
	for _, v := range []any{nil, "x", 1.0, []any{}, map[string]any{}, map[string]any{"status": "success", "data": "x"},
		map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": "x"}},
		map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{"x"}}},
		map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{map[string]any{"metric": map[string]any{"instance": "a"}, "values": []any{[]any{1000.0}}}}}},
	} {
		r, err := NormalizePrometheusRange(promRequest, v)
		if err != nil || r.Status != Unavailable || r.Reason != ReadFailed {
			t.Fatalf("%#v: %+v, %v", v, r, err)
		}
	}
}

func TestNormalizePrometheusBoundsInstances(t *testing.T) {
	var result []any
	for i := 0; i <= MaxHosts; i++ {
		result = append(result, map[string]any{"metric": map[string]any{"instance": string(rune('a' + i))}, "values": []any{}})
	}
	doc := map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": result}}
	if r, _ := NormalizePrometheusRange(promRequest, doc); r.Status != Unavailable || len(r.Series) != 0 {
		t.Fatalf("too many instances: %+v", r)
	}
	doc["data"].(map[string]any)["result"] = result[:MaxHosts]
	if r, _ := NormalizePrometheusRange(promRequest, doc); len(r.Series) != MaxHosts {
		t.Fatalf("max instances: %+v", r)
	}
}

func TestNormalizePrometheusRefusesRequestsPlannerRefuses(t *testing.T) {
	for _, q := range []Request{
		{Metric: RunningThreads, From: 1000, To: 1120, Step: 60},
		{Metric: "nope", From: 1000, To: 1120, Step: 60},
		{Metric: CPU, From: 1000, To: 900, Step: 60},
		{Metric: CPU, From: 1000, To: 1120, Step: 0},
	} {
		if _, err := NormalizePrometheusRange(q, prometheusFixture(t, "success")); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}

// The helper takes decoded data only. Run it from an empty directory with
// every temp location redirected there; anything it wrote would show up.
func TestNormalizePrometheusWritesNothing(t *testing.T) {
	doc := prometheusFixture(t, "success")
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Chdir(dir)
	if r, _ := NormalizePrometheusRange(promRequest, doc); r.Status != OK {
		t.Fatalf("%+v", r)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("wrote %v, %v", entries, err)
	}
}
