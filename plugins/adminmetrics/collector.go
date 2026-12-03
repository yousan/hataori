package adminmetrics

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// RawHost contains only resource counters, not host names or process metadata.
// Tests inject fixtures here and never execute platform probes.
type RawHost struct {
	Stat, Meminfo, Loadavg             []byte
	DiskTotal, DiskFree, DiskAvailable uint64
	StatOK, MemoryOK, LoadOK, DiskOK   bool
	Unsupported                        bool
}
type HostReader func() RawHost
type ThreadReader interface {
	GrantScopes(context.Context) ([]string, error)
	Threads(context.Context, control.Filter) ([]control.ThreadInfo, error)
}
type Sample struct {
	At         int64
	Values     [len(Metrics)]Observation
	Visibility [32]byte
}

type Collector struct {
	ReadHost   HostReader
	Threads    ThreadReader
	Interval   time.Duration
	previous   []uint64
	previousAt time.Time
}

func cpuCounters(b []byte) ([]uint64, error) {
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return nil, fmt.Errorf("invalid cpu counters")
	}
	n := make([]uint64, 8) // guest counters are already included in user/nice.
	for i := range n {
		v, e := strconv.ParseUint(f[i+1], 10, 64)
		if e != nil {
			return nil, fmt.Errorf("invalid cpu counters")
		}
		n[i] = v
	}
	return n, nil
}
func (c *Collector) cpu(raw RawHost, now time.Time) Observation {
	previous, previousAt := c.previous, c.previousAt
	c.previous = nil
	if !raw.StatOK {
		return absent(Unavailable, ReadFailed)
	}
	n, err := cpuCounters(raw.Stat)
	if err != nil {
		return absent(Unavailable, ReadFailed)
	}
	c.previous, c.previousAt = n, now
	if previous == nil || !now.After(previousAt) || now.Sub(previousAt) > c.Interval+5*time.Second {
		return absent(Missing, Warmup)
	}
	var total, idle float64
	for i := range n {
		if n[i] < previous[i] {
			return absent(Missing, CounterReset)
		}
		d := float64(n[i] - previous[i])
		total += d
		if i == 3 || i == 4 {
			idle += d
		}
	}
	if total == 0 {
		return absent(Missing, CounterReset)
	}
	return value(100 * (total - idle) / total)
}
func memory(b []byte) map[string]uint64 {
	out := map[string]uint64{}
	s := bufio.NewScanner(strings.NewReader(string(b)))
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		n, e := strconv.ParseUint(f[1], 10, 64)
		if e != nil || n > (1<<63)/1024 {
			continue
		}
		out[strings.TrimSuffix(f[0], ":")] = n * 1024
	}
	return out
}
func (c *Collector) Sample(ctx context.Context, now time.Time) Sample {
	s := Sample{At: now.Unix()}
	for i := range s.Values {
		s.Values[i] = absent(Unavailable, ReadFailed)
	}
	raw := c.ReadHost()
	if raw.Unsupported {
		for i := 0; i < 8; i++ {
			s.Values[i] = absent(Unsupported, PlatformUnsupported)
		}
	} else {
		s.Values[0] = c.cpu(raw, now)
		if raw.MemoryOK {
			m := memory(raw.Meminfo)
			for _, p := range []struct {
				total, free      string
				used, totalIndex int
			}{{"MemTotal", "MemAvailable", 1, 2}, {"SwapTotal", "SwapFree", 3, 4}} {
				t, ok := m[p.total]
				f, fok := m[p.free]
				if ok && fok && f <= t {
					s.Values[p.used] = value(float64(t - f))
					s.Values[p.totalIndex] = value(float64(t))
				}
			}
		}
		if raw.DiskOK && raw.DiskFree <= raw.DiskTotal && raw.DiskAvailable <= raw.DiskFree {
			s.Values[5] = value(float64(raw.DiskTotal - raw.DiskFree))
			s.Values[6] = value(float64(raw.DiskAvailable))
		}
		if raw.LoadOK {
			f := strings.Fields(string(raw.Loadavg))
			if len(f) > 0 {
				n, e := strconv.ParseFloat(f[0], 64)
				if e == nil {
					s.Values[7] = value(n)
				}
			}
		}
	}
	// Do not let missing/slow grant data consume the whole host-sampling budget.
	threadCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	s.Values[8], s.Visibility = readThreads(threadCtx, c.Threads)
	return s
}

// Only granted Threads results contribute. No metadata or identities are stored.
// A digest binds stored counts to explicit lifecycle grant scopes, not thread
// membership. It is not an authority token. Query rechecks the live grant.
func readThreads(ctx context.Context, reader ThreadReader) (Observation, [32]byte) {
	if reader == nil {
		return absent(Unavailable, AccessUnavailable), [32]byte{}
	}
	scopes, e := reader.GrantScopes(ctx)
	if e != nil {
		return absent(Unavailable, AccessUnavailable), [32]byte{}
	}
	scopes = append([]string{}, scopes...)
	sort.Strings(scopes)
	b, _ := json.Marshal(scopes)
	key := sha256.Sum256(b)
	rows, e := reader.Threads(ctx, control.Filter{})
	if e != nil {
		return absent(Unavailable, AccessUnavailable), [32]byte{}
	}
	count := 0
	for _, r := range rows {
		if r.Availability != nil && r.Availability.State != "ready" {
			return absent(Unavailable, AccessUnavailable), key
		}
		if r.State == control.Running {
			count++
		}
	}
	return value(float64(count)), key
}
