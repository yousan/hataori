package adminmetrics

import (
	"errors"
	"strconv"
	"strings"
)

// PrometheusPlanSettings contains already accepted query settings only. It does
// not load settings, resolve credentials or configure a transport. Overrides use
// source metric IDs; RunningThreads always belongs to hataori, not Prometheus.
type PrometheusPlanSettings struct {
	MountPoint string
	Queries    map[Metric]string
}

// PrometheusQueryPlan is inert input for a future query_range caller. Request
// retains the selected host for that caller; the expression groups by instance
// where needed and does not interpolate a host selector from user input.
type PrometheusQueryPlan struct {
	Request Request
	Query   string
}

// PlanPrometheusQuery selects one expression and a bounded inclusive grid. A
// zero step requests automatic selection: the smallest positive whole-second
// step giving at most MaxPoints. Explicit steps must already meet those bounds
// and cannot exceed a nonempty window. A single-instant window uses step 1.
// Empty overrides are errors, never a request to fall back to a default.
func PlanPrometheusQuery(q Request, s PrometheusPlanSettings) (PrometheusQueryPlan, error) {
	invalid := errors.New("invalid Prometheus query plan")
	if q.From < 0 || q.To < q.From || q.To-q.From > MaxRange || q.Step < 0 || q.Metric == RunningThreads {
		return PrometheusQueryPlan{}, invalid
	}
	span := q.To - q.From
	if q.Step == 0 {
		q.Step = span/MaxPoints + 1
	}
	if (span > 0 && q.Step > span) || (span == 0 && q.Step != 1) {
		return PrometheusQueryPlan{}, invalid
	}
	if validate(q) != nil {
		return PrometheusQueryPlan{}, invalid
	}
	for metric, query := range s.Queries {
		if metricIndex(metric) < 0 || metric == RunningThreads || strings.TrimSpace(query) == "" {
			return PrometheusQueryPlan{}, invalid
		}
	}
	query, overridden := s.Queries[q.Metric]
	if !overridden {
		switch q.Metric {
		case CPU:
			query = `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`
		case MemoryUsed:
			query = "node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes"
		case MemoryTotal:
			query = "node_memory_MemTotal_bytes"
		case SwapUsed:
			query = "node_memory_SwapTotal_bytes - node_memory_SwapFree_bytes"
		case SwapTotal:
			query = "node_memory_SwapTotal_bytes"
		case DiskUsed, DiskFree:
			if strings.TrimSpace(s.MountPoint) == "" {
				return PrometheusQueryPlan{}, invalid
			}
			// PromQL double-quoted strings accept Go string escaping. Quote the
			// entire mount value so it cannot add matchers or expression text.
			selector := "{mountpoint=" + strconv.Quote(s.MountPoint) + "}"
			if q.Metric == DiskUsed {
				query = "node_filesystem_size_bytes" + selector + " - node_filesystem_free_bytes" + selector
			} else {
				query = "node_filesystem_avail_bytes" + selector
			}
		case Load:
			query = "node_load1"
		}
	}
	return PrometheusQueryPlan{Request: q, Query: query}, nil
}
