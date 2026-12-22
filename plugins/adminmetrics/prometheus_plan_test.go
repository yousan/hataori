package adminmetrics

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func TestPrometheusPlanDefaultsAndOverrides(t *testing.T) {
	defaults := []struct {
		metric Metric
		query  string
	}{
		{CPU, `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`},
		{MemoryUsed, "node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes"},
		{MemoryTotal, "node_memory_MemTotal_bytes"},
		{SwapUsed, "node_memory_SwapTotal_bytes - node_memory_SwapFree_bytes"},
		{SwapTotal, "node_memory_SwapTotal_bytes"},
		{DiskUsed, `node_filesystem_size_bytes{mountpoint="/data"} - node_filesystem_free_bytes{mountpoint="/data"}`},
		{DiskFree, `node_filesystem_avail_bytes{mountpoint="/data"}`},
		{Load, "node_load1"},
	}
	for _, tt := range defaults {
		t.Run(string(tt.metric), func(t *testing.T) {
			q := Request{Metric: tt.metric, From: 100, To: 200, Step: 10, Host: "selected-instance"}
			settings := PrometheusPlanSettings{MountPoint: "/data"}
			p, err := PlanPrometheusQuery(q, settings)
			if err != nil || p.Query != tt.query || p.Request != q {
				t.Fatalf("default: %+v, %v", p, err)
			}
			settings.Queries = map[Metric]string{tt.metric: "custom_metric{job=\"test\"}"}
			p, err = PlanPrometheusQuery(q, settings)
			if err != nil || p.Query != settings.Queries[tt.metric] || p.Request != q {
				t.Fatalf("override: %+v, %v", p, err)
			}
			// Changing any one metric leaves every other default untouched.
			for _, other := range defaults {
				if other.metric == tt.metric {
					continue
				}
				q.Metric = other.metric
				p, err = PlanPrometheusQuery(q, settings)
				if err != nil || p.Query != other.query {
					t.Fatalf("override changed %s: %+v, %v", other.metric, p, err)
				}
			}
		})
	}
}

func TestPrometheusPlanSteps(t *testing.T) {
	for _, tt := range []struct {
		name       string
		from, span int64
		step, want int64
	}{
		{"instant auto", 0, 0, 0, 1},
		{"instant explicit", 100, 0, 1, 1},
		{"one second", 0, 1, 0, 1},
		{"inclusive limit", 100, MaxPoints - 1, 0, 1},
		{"one past limit", 100, MaxPoints, 0, 2},
		{"two step limit", 0, 2*MaxPoints - 1, 0, 2},
		{"two step overflow", 0, 2 * MaxPoints, 0, 3},
		{"seven days", 0, MaxRange, 0, 591},
		{"explicit", 100, MaxRange, 600, 600},
		{"window step", 100, 10, 10, 10},
		{"near int64 end", math.MaxInt64 - 100, 100, 0, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q := Request{Metric: CPU, From: tt.from, To: tt.from + tt.span, Step: tt.step}
			p, err := PlanPrometheusQuery(q, PrometheusPlanSettings{})
			if err != nil || p.Request.Step != tt.want {
				t.Fatalf("plan: %+v, %v; want step %d", p, err, tt.want)
			}
			if tt.span/p.Request.Step+1 > MaxPoints {
				t.Fatal("inclusive point limit exceeded")
			}
		})
	}
}

func TestPrometheusPlanRefusals(t *testing.T) {
	for _, tt := range []struct {
		name string
		q    Request
		s    PrometheusPlanSettings
	}{
		{"negative start", Request{Metric: CPU, From: -1, To: 10}, PrometheusPlanSettings{}},
		{"reversed", Request{Metric: CPU, From: 10, To: 9}, PrometheusPlanSettings{}},
		{"too long", Request{Metric: CPU, To: MaxRange + 1}, PrometheusPlanSettings{}},
		{"overflow span", Request{Metric: CPU, From: math.MinInt64, To: math.MaxInt64}, PrometheusPlanSettings{}},
		{"negative step", Request{Metric: CPU, To: 10, Step: -1}, PrometheusPlanSettings{}},
		{"too many points", Request{Metric: CPU, To: MaxPoints, Step: 1}, PrometheusPlanSettings{}},
		{"step past window", Request{Metric: CPU, To: 10, Step: 11}, PrometheusPlanSettings{}},
		{"instant large step", Request{Metric: CPU, Step: 2}, PrometheusPlanSettings{}},
		{"unknown metric", Request{Metric: "unknown", To: 10}, PrometheusPlanSettings{}},
		{"threads excluded", Request{Metric: RunningThreads, To: 10}, PrometheusPlanSettings{}},
		{"long host", Request{Metric: CPU, To: 10, Host: strings.Repeat("x", 129)}, PrometheusPlanSettings{}},
		{"missing mount", Request{Metric: DiskUsed, To: 10}, PrometheusPlanSettings{}},
		{"blank mount", Request{Metric: DiskFree, To: 10}, PrometheusPlanSettings{MountPoint: " \t"}},
		{"empty override", Request{Metric: CPU, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{CPU: ""}}},
		{"blank override", Request{Metric: CPU, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{CPU: " \n\t"}}},
		{"unknown override", Request{Metric: CPU, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{"unknown": "custom"}}},
		{"threads override", Request{Metric: CPU, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{RunningThreads: "custom"}}},
		{"empty other override", Request{Metric: CPU, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{Load: ""}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, err := PlanPrometheusQuery(tt.q, tt.s)
			if err == nil || p != (PrometheusQueryPlan{}) || err.Error() != "invalid Prometheus query plan" {
				t.Fatalf("expected safe refusal, got %+v, %v", p, err)
			}
		})
	}
}

func TestPrometheusPlanMountLiteral(t *testing.T) {
	for _, mount := range []string{"/", "/data", "/with\"quote", "/back\\slash", "/line\nfeed", "/日本語"} {
		q := Request{Metric: DiskFree, To: 10}
		p, err := PlanPrometheusQuery(q, PrometheusPlanSettings{MountPoint: mount})
		if err != nil {
			t.Fatal(err)
		}
		literal := strings.TrimSuffix(strings.TrimPrefix(p.Query, "node_filesystem_avail_bytes{mountpoint="), "}")
		got, err := strconv.Unquote(literal)
		if err != nil || got != mount {
			t.Fatalf("mount %q became %q: %v", mount, got, err)
		}
	}
	// A disk override need not use node_exporter's mountpoint label at all.
	p, err := PlanPrometheusQuery(Request{Metric: DiskUsed, To: 10}, PrometheusPlanSettings{Queries: map[Metric]string{DiskUsed: "custom_disk_used"}})
	if err != nil || p.Query != "custom_disk_used" {
		t.Fatalf("disk override without mount: %+v, %v", p, err)
	}
}
