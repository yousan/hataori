// Package adminmetrics implements resource sources in a separate plugin process.
// It does not register a core collector, listener or dashboard operation.
package adminmetrics

import (
	"context"
	"errors"
	"math"
)

type Metric string

const (
	CPU            Metric = "cpu_percent"
	MemoryUsed     Metric = "memory_used_bytes"
	MemoryTotal    Metric = "memory_total_bytes"
	SwapUsed       Metric = "swap_used_bytes"
	SwapTotal      Metric = "swap_total_bytes"
	DiskUsed       Metric = "disk_used_bytes"
	DiskFree       Metric = "disk_free_bytes"
	Load           Metric = "load1"
	RunningThreads Metric = "running_threads"
)

var Metrics = [...]Metric{CPU, MemoryUsed, MemoryTotal, SwapUsed, SwapTotal, DiskUsed, DiskFree, Load, RunningThreads}

type Status string

const (
	OK          Status = "ok"
	Missing     Status = "missing"
	Unsupported Status = "unsupported"
	Unavailable Status = "unavailable"
	Partial     Status = "partial"
)

// Reasons are an allowlist, never errors returned by an OS, socket or server.
type Reason string

const (
	NoSample            Reason = "no_sample"
	Warmup              Reason = "cpu_warmup"
	CounterReset        Reason = "counter_reset"
	ReadFailed          Reason = "read_failed"
	PlatformUnsupported Reason = "platform_unsupported"
	AccessUnavailable   Reason = "access_unavailable"
	VisibilityChanged   Reason = "visibility_changed"
)

type Observation struct {
	Value  *float64 `json:"value"`
	Status Status   `json:"status"`
	Reason Reason   `json:"reason,omitempty"`
}

func value(n float64) Observation {
	if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return absent(Unavailable, ReadFailed)
	}
	return Observation{Value: &n, Status: OK}
}
func absent(s Status, r Reason) Observation { return Observation{Status: s, Reason: r} }

// Request/Response are plugin-local data shapes, coordinated with #1239.
// Their existence is not a runtime operation or permission to expose a view.
type Request struct {
	Metric Metric `json:"metric"`
	From   int64  `json:"from"`
	To     int64  `json:"to"`
	Step   int64  `json:"step"`
	Host   string `json:"host,omitempty"`
}
type Point struct {
	At int64 `json:"at"`
	Observation
}
type Series struct {
	Host   string  `json:"host"`
	Points []Point `json:"points"`
}
type Response struct {
	Metric Metric   `json:"metric"`
	Unit   string   `json:"unit"`
	Series []Series `json:"series"`
	Status Status   `json:"status"`
	Reason Reason   `json:"reason,omitempty"`
}
type Source interface {
	Query(context.Context, Request) (Response, error)
}

const MaxPoints = 1024
const HistorySlots = 10081
const MaxHosts = 8
const MaxRange = 7 * 24 * 60 * 60

func metricIndex(m Metric) int {
	for i, candidate := range Metrics {
		if candidate == m {
			return i
		}
	}
	return -1
}
func unit(m Metric) string {
	switch m {
	case CPU:
		return "percent"
	case Load:
		return "load"
	case RunningThreads:
		return "threads"
	default:
		return "bytes"
	}
}
func validate(q Request) error {
	if metricIndex(q.Metric) < 0 || q.From < 0 || q.To < q.From || q.To-q.From > MaxRange || q.Step < 1 || (q.To-q.From)/q.Step >= MaxPoints || len(q.Host) > 128 {
		return errors.New("invalid metrics range")
	}
	return nil
}

func summarize(r *Response) {
	var ok, gap, unsupported, unavailable bool
	reason := NoSample
	for _, s := range r.Series {
		for _, p := range s.Points {
			switch p.Status {
			case OK:
				ok = true
			case Unsupported:
				unsupported = true
				gap = true
			case Unavailable:
				unavailable = true
				gap = true
				if p.Reason != "" {
					reason = p.Reason
				}
			default:
				gap = true
			}
		}
	}
	r.Reason = ""
	switch {
	case ok && gap:
		r.Status = Partial
	case ok:
		r.Status = OK
	case unsupported && !unavailable:
		r.Status = Unsupported
		r.Reason = PlatformUnsupported
	default:
		r.Status = Unavailable
		r.Reason = reason
	}
}
