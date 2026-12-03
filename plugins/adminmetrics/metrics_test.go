package adminmetrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func fixture(t *testing.T, n string) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join("testdata", n))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func rawFixture(t *testing.T) RawHost {
	return RawHost{Stat: fixture(t, "proc-stat-before.txt"), Meminfo: fixture(t, "proc-meminfo.txt"), Loadavg: fixture(t, "proc-loadavg.txt"), StatOK: true, MemoryOK: true, LoadOK: true, DiskOK: true, DiskTotal: 1000000, DiskFree: 400000, DiskAvailable: 300000}
}

type threadFunc func(context.Context, control.Filter) ([]control.ThreadInfo, error)

func (f threadFunc) Threads(ctx context.Context, q control.Filter) ([]control.ThreadInfo, error) {
	return f(ctx, q)
}
func (f threadFunc) GrantScopes(context.Context) ([]string, error) { return []string{"fixture"}, nil }

func grantedThreads() threadFunc {
	return func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return []control.ThreadInfo{{ID: 1, Scope: "fixture", State: control.Running}, {ID: 2, Scope: "fixture", State: control.Idle}}, nil
	}
}
func requireValue(t *testing.T, o Observation, n float64) {
	t.Helper()
	if o.Status != OK || o.Value == nil || *o.Value != n {
		t.Fatalf("got %+v want %v", o, n)
	}
}
func requireGap(t *testing.T, o Observation, s Status, r Reason) {
	t.Helper()
	if o.Value != nil || o.Status != s || o.Reason != r {
		t.Fatalf("got %+v want %s/%s gap", o, s, r)
	}
}

func TestCollectorCounterDeltasAndAvailableMemory(t *testing.T) {
	raw := rawFixture(t)
	c := Collector{ReadHost: func() RawHost { return raw }, Threads: grantedThreads(), Interval: time.Minute}
	start := time.Unix(1800000000, 0)
	a := c.Sample(context.Background(), start)
	requireGap(t, a.Values[0], Missing, Warmup)
	raw.Stat = fixture(t, "proc-stat-after.txt")
	b := c.Sample(context.Background(), start.Add(time.Minute))
	// Total delta200; idle+iowait130. Guest delta20 is already in user.
	for i, n := range []float64{35, 5000000 * 1024, 8000000 * 1024, 500000 * 1024, 2000000 * 1024, 600000, 300000, 1.25, 1} {
		requireValue(t, b.Values[i], n)
	}
	requireGap(t, c.Sample(context.Background(), start.Add(2*time.Minute)).Values[0], Missing, CounterReset)
	raw.Stat = fixture(t, "proc-stat-before.txt")
	requireGap(t, c.Sample(context.Background(), start.Add(3*time.Minute)).Values[0], Missing, CounterReset)
	raw.Stat = fixture(t, "proc-stat-after.txt")
	requireGap(t, c.Sample(context.Background(), start.Add(5*time.Minute)).Values[0], Missing, Warmup)
	raw.MemoryOK = false
	raw.Loadavg = []byte("NaN 0 0")
	raw.DiskAvailable = 2000000
	b = c.Sample(context.Background(), start.Add(6*time.Minute))
	for _, i := range []int{1, 2, 3, 4, 5, 6, 7} {
		requireGap(t, b.Values[i], Unavailable, ReadFailed)
	}
}

func TestUnsupportedMetricsAndGrantFailures(t *testing.T) {
	c := Collector{ReadHost: func() RawHost { return RawHost{Unsupported: true} }, Threads: grantedThreads(), Interval: time.Minute}
	s := c.Sample(context.Background(), time.Unix(1800000000, 0))
	for i := 0; i < 8; i++ {
		requireGap(t, s.Values[i], Unsupported, PlatformUnsupported)
	}
	requireValue(t, s.Values[8], 1)
	c.Threads = threadFunc(func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return nil, errors.New("private failure details")
	})
	requireGap(t, c.Sample(context.Background(), time.Now()).Values[8], Unavailable, AccessUnavailable)
	c.Threads = threadFunc(func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return []control.ThreadInfo{{ID: 1, State: control.Running, Availability: &control.MachineAvailability{State: "away"}}}, nil
	})
	requireGap(t, c.Sample(context.Background(), time.Now()).Values[8], Unavailable, AccessUnavailable)
	// Empty successful grant-visible list is a real zero, unlike refusal.
	c.Threads = threadFunc(func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return []control.ThreadInfo{}, nil
	})
	requireValue(t, c.Sample(context.Background(), time.Now()).Values[8], 0)
}

type fakeClock struct {
	now       time.Time
	waits     int
	limit     int
	afterWait func(int)
}

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) Wait(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.waits >= c.limit {
		return context.Canceled
	}
	c.now = c.now.Add(d)
	c.waits++
	if c.afterWait != nil {
		c.afterWait(c.waits)
	}
	return nil
}
func history(t *testing.T, retention int64) *History {
	t.Helper()
	h, e := OpenHistory(t.TempDir(), 60, retention)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { h.Close() })
	return h
}
func numericSample(at int64, n float64) Sample {
	s := Sample{At: at}
	for i := range s.Values {
		s.Values[i] = value(n)
	}
	return s
}

func TestSevenDayRetentionAndRestart(t *testing.T) {
	dir := t.TempDir()
	h, e := OpenHistory(dir, 60, MaxRange)
	if e != nil {
		t.Fatal(e)
	}
	start := int64(1800000000)
	clock := fakeClock{now: time.Unix(start, 0)}
	for _, at := range []int64{start, start + 3600, start + MaxRange} {
		if e = h.Add(numericSample(at, 42)); e != nil {
			t.Fatal(e)
		}
	}
	clock.now = clock.now.Add(7*24*time.Hour + time.Hour)
	if e = h.Prune(clock.Now().Unix()); e != nil {
		t.Fatal(e)
	}
	if h.rows[(start/60)%HistorySlots].At != 0 {
		t.Fatal("expired sample retained")
	}
	if h.rows[((start+3600)/60)%HistorySlots].At == 0 {
		t.Fatal("boundary sample pruned")
	}
	h.Close()
	h, e = OpenHistory(dir, 60, MaxRange)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	b := Builtin{History: h, Clock: &clock, Collector: &Collector{}}
	r, e := b.Query(context.Background(), Request{Metric: MemoryUsed, From: start + 3600, To: start + 3600, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	requireValue(t, r.Series[0].Points[0].Observation, 42)
	info, e := os.Stat(filepath.Join(dir, "resource-history-v1", "samples.bin"))
	if e != nil || info.Size() != HistoryBytes {
		t.Fatalf("size: %v %v", info, e)
	}
	if e = h.Add(numericSample(start+MaxRange-HistorySlots*60, 1)); e == nil {
		t.Fatal("accepted backwards clock")
	}
}

func TestStoppedSamplingHasTenMinuteGap(t *testing.T) {
	h := history(t, MaxRange)
	start := int64(1800000000)
	for _, at := range []int64{start, start + 11*60} {
		if e := h.Add(numericSample(at, 4)); e != nil {
			t.Fatal(e)
		}
	}
	b := Builtin{History: h, Clock: &fakeClock{now: time.Unix(start+11*60, 0)}, Collector: &Collector{}}
	r, e := b.Query(context.Background(), Request{Metric: MemoryUsed, From: start, To: start + 11*60, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != Partial || len(r.Series[0].Points) != 12 {
		t.Fatalf("unexpected response %+v", r)
	}
	for i, p := range r.Series[0].Points {
		if i == 0 || i == 11 {
			requireValue(t, p.Observation, 4)
		} else {
			requireGap(t, p.Observation, Missing, NoSample)
		}
	}
	r, e = b.Query(context.Background(), Request{Metric: MemoryUsed, From: start + 1, To: start + 1, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	requireGap(t, r.Series[0].Points[0].Observation, Missing, NoSample)
	if _, e = b.Query(context.Background(), Request{Metric: MemoryUsed, From: start, To: start + MaxRange, Step: 60}); e == nil {
		t.Fatal("unbounded query accepted")
	}
}

func TestHistoryNeverOverwritesForeignOrLinkedFiles(t *testing.T) {
	for _, kind := range []string{"foreign", "symlink", "hardlink", "directory-link", "in-use", "settings"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			sub := filepath.Join(dir, "resource-history-v1")
			if e := os.Mkdir(sub, 0700); e != nil {
				t.Fatal(e)
			}
			foreign := filepath.Join(dir, "precious")
			original := []byte("unrelated uncommitted work")
			if e := os.WriteFile(foreign, original, 0600); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(sub, "samples.bin")
			switch kind {
			case "foreign":
				os.WriteFile(path, original, 0600)
			case "symlink":
				os.Symlink(foreign, path)
			case "hardlink":
				os.Link(foreign, path)
			case "directory-link":
				os.Remove(sub)
				os.Symlink(dir, sub)
			case "in-use", "settings":
				h, e := OpenHistory(dir, 60, MaxRange)
				if e != nil {
					t.Fatal(e)
				}
				defer h.Close()
				if kind == "settings" {
					h.Close()
				}
			}
			interval := int64(60)
			if kind == "settings" {
				interval = 120
			}
			if h, e := OpenHistory(dir, interval, MaxRange); e == nil {
				h.Close()
				t.Fatal("unsafe history accepted")
			}
			b, e := os.ReadFile(foreign)
			if e != nil || string(b) != string(original) {
				t.Fatal("foreign work changed")
			}
		})
	}
}

func TestGrantRevalidatedWithoutErasingLifecycleHistory(t *testing.T) {
	h := history(t, MaxRange)
	at := int64(1800000000)
	reader := grantedThreads()
	o, k := readThreads(context.Background(), reader)
	s := numericSample(at, 0)
	s.Values[8] = o
	s.Visibility = k
	if e := h.Add(s); e != nil {
		t.Fatal(e)
	}
	c := &Collector{Threads: reader}
	b := Builtin{History: h, Collector: c, Clock: &fakeClock{now: time.Unix(at, 0)}}
	q := Request{Metric: RunningThreads, From: at, To: at, Step: 60}
	r, e := b.Query(context.Background(), q)
	if e != nil {
		t.Fatal(e)
	}
	requireValue(t, r.Series[0].Points[0].Observation, 1)
	c.Threads = threadFunc(func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return []control.ThreadInfo{{ID: 2, Scope: "fixture", State: control.Idle}}, nil
	})
	r, _ = b.Query(context.Background(), q)
	requireValue(t, r.Series[0].Points[0].Observation, 1)
	// Availability changes invalidate new counts, not already-observed history.
	c.Threads = threadFunc(func(context.Context, control.Filter) ([]control.ThreadInfo, error) {
		return []control.ThreadInfo{{Availability: &control.MachineAvailability{State: "away"}}}, nil
	})
	r, _ = b.Query(context.Background(), q)
	requireValue(t, r.Series[0].Points[0].Observation, 1)
	c.Threads = scopedThreads{threadFunc: reader, scopes: []string{"different"}}
	r, _ = b.Query(context.Background(), q)
	requireGap(t, r.Series[0].Points[0].Observation, Missing, VisibilityChanged)
	c.Threads = nil
	r, _ = b.Query(context.Background(), q)
	requireGap(t, r.Series[0].Points[0].Observation, Unavailable, AccessUnavailable)
	if r.Series[0].Host != "hataori" {
		t.Fatal("count attributed to physical host")
	}
}

func TestSettingsAndJSONNull(t *testing.T) {
	s, e := ReadSettings(strings.NewReader(`{"data_directory":"test-data"}`))
	if e != nil || s.Interval != 60 || s.Retention != MaxRange || s.Source != "builtin" {
		t.Fatalf("settings: %+v %v", s, e)
	}
	for _, s := range []string{`{}`, `{"data_directory":"x","source":"snmp"}`, `{"data_directory":"x","sampling_interval_seconds":1}`, `{"data_directory":"x","retention_seconds":9999999}`, `{"data_directory":"x","other":1}`, `{"data_directory":"x"} {}`} {
		if _, e := ReadSettings(strings.NewReader(s)); e == nil {
			t.Fatalf("accepted %s", s)
		}
	}
	b, _ := json.Marshal(Point{At: 60, Observation: absent(Missing, NoSample)})
	if !strings.Contains(string(b), `"value":null`) {
		t.Fatalf("gap not null: %s", b)
	}
}

func TestSyntheticThirtyMinuteDump(t *testing.T) {
	raw := rawFixture(t)
	clock := &fakeClock{now: time.Unix(1800000000, 0), limit: 31}
	clock.afterWait = func(n int) { raw.Stat = []byte(fmtCPU(n)) }
	h := history(t, MaxRange)
	b := Builtin{History: h, Clock: clock, Collector: &Collector{ReadHost: func() RawHost { return raw }, Threads: grantedThreads(), Interval: time.Minute}}
	if e := b.Run(context.Background()); e != context.Canceled {
		t.Fatal(e)
	}
	var dump []Response
	for _, m := range Metrics {
		r, e := b.Query(context.Background(), Request{Metric: m, From: 1800000060, To: 1800001860, Step: 60})
		if e != nil {
			t.Fatal(e)
		}
		if len(r.Series[0].Points) != 31 {
			t.Fatal("missing ticks")
		}
		dump = append(dump, r)
	}
	bytes, e := json.MarshalIndent(dump, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	bytes = append(bytes, '\n')
	// Opt-in regeneration still uses only synthetic inputs and temporary history.
	if os.Getenv("UPDATE_METRICS_SYNTHETIC") == "1" {
		if e = os.WriteFile("testdata/synthetic-30m.json", bytes, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if string(fixture(t, "synthetic-30m.json")) != string(bytes) {
		t.Fatal("synthetic dump differs; inspect before regenerating")
	}
}

func fmtCPU(n int) string {
	return fmt.Sprintf("cpu %d 10 %d %d %d %d %d 10 20 0\n", 100+40*n, 20+20*n, 800+120*n, 50+10*n, 5+5*n, 5+5*n)
}

func TestDelayedTickIsGapAndCPUWarmsAgain(t *testing.T) {
	raw := rawFixture(t)
	clock := &fakeClock{now: time.Unix(1800000000, 0), limit: 7}
	clock.afterWait = func(n int) {
		raw.Stat = []byte(fmtCPU(n))
		if n == 5 {
			clock.now = clock.now.Add(6 * time.Second)
		}
	}
	b := Builtin{History: history(t, MaxRange), Clock: clock, Collector: &Collector{ReadHost: func() RawHost { return raw }, Threads: grantedThreads(), Interval: time.Minute}}
	if e := b.Run(context.Background()); e != context.Canceled {
		t.Fatal(e)
	}
	r, e := b.Query(context.Background(), Request{Metric: CPU, From: 1800000300, To: 1800000360, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	requireGap(t, r.Series[0].Points[0].Observation, Missing, NoSample)
	requireGap(t, r.Series[0].Points[1].Observation, Missing, Warmup)
}

func TestRingWrapAndTornRecordNeverBecomeZero(t *testing.T) {
	dir := t.TempDir()
	h, e := OpenHistory(dir, 60, MaxRange)
	if e != nil {
		t.Fatal(e)
	}
	start := int64(1800000000)
	if e = h.Add(numericSample(start, 8)); e != nil {
		t.Fatal(e)
	}
	later := start + HistorySlots*60
	if e = h.Add(numericSample(later, 9)); e != nil {
		t.Fatal(e)
	}
	i := (later / 60) % HistorySlots
	h.Close()
	f, e := os.OpenFile(filepath.Join(dir, "resource-history-v1", "samples.bin"), os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteAt([]byte{255}, headerSize+i*recordSize+50); e != nil {
		t.Fatal(e)
	}
	f.Close()
	h, e = OpenHistory(dir, 60, MaxRange)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	b := Builtin{History: h, Clock: &fakeClock{now: time.Unix(later, 0)}, Collector: &Collector{}}
	r, e := b.Query(context.Background(), Request{Metric: MemoryUsed, From: later, To: later, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	requireGap(t, r.Series[0].Points[0].Observation, Missing, NoSample)
}

type scopedThreads struct {
	threadFunc
	scopes []string
}

func (s scopedThreads) GrantScopes(context.Context) ([]string, error) { return s.scopes, nil }

func TestDirectorySubstitutionCannotRedirectHistory(t *testing.T) {
	for _, kind := range []string{"replacement", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, "checked")
			if e := os.Mkdir(path, 0700); e != nil {
				t.Fatal(e)
			}
			before, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			foreign := t.TempDir()
			precious := filepath.Join(foreign, "samples.bin")
			if e := os.WriteFile(precious, []byte("precious"), 0600); e != nil {
				t.Fatal(e)
			}
			root, e := checkedRoot(func() (*os.Root, error) {
				if e := os.Rename(path, filepath.Join(base, "original")); e != nil {
					return nil, e
				}
				if kind == "symlink" {
					e = os.Symlink(foreign, path)
				} else {
					e = os.Mkdir(path, 0700)
				}
				if e != nil {
					return nil, e
				}
				return os.OpenRoot(path)
			}, before)
			if e == nil {
				root.Close()
				t.Fatal("accepted substituted directory")
			}
			b, e := os.ReadFile(precious)
			if e != nil || string(b) != "precious" {
				t.Fatal("foreign file changed")
			}
		})
	}
}

func TestValidHistoryHardlinkRefusedWithoutMutation(t *testing.T) {
	dir := t.TempDir()
	h, e := OpenHistory(dir, 60, MaxRange)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Add(numericSample(1800000000, 42)); e != nil {
		t.Fatal(e)
	}
	h.Close()
	path := filepath.Join(dir, "resource-history-v1", "samples.bin")
	copyPath := filepath.Join(t.TempDir(), "precious")
	if e = os.Link(path, copyPath); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(copyPath)
	if e != nil {
		t.Fatal(e)
	}
	if h, e = OpenHistory(dir, 60, MaxRange); e == nil {
		h.Close()
		t.Fatal("accepted linked valid history")
	}
	after, e := os.ReadFile(copyPath)
	if e != nil || string(after) != string(before) {
		t.Fatal("linked data changed")
	}
}

func TestSlowReadPrunesExpiredRecordsAndClockRecovery(t *testing.T) {
	start := int64(1800000000)
	h := history(t, 60)
	if e := h.Add(numericSample(start, 1)); e != nil {
		t.Fatal(e)
	}
	clock := &fakeClock{now: time.Unix(start, 0), limit: 4}
	raw := rawFixture(t)
	b := Builtin{History: h, Clock: clock, Collector: &Collector{Interval: time.Minute, Threads: grantedThreads(), ReadHost: func() RawHost { clock.now = clock.now.Add(6 * time.Second); return raw }}}
	if e := b.Run(context.Background()); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if h.rows[(start/60)%HistorySlots].At != 0 {
		t.Fatal("late reads retained expired sample")
	}
	// A corrected clock preserves future records while other slots collect.
	if e := h.Add(numericSample(start+2*MaxRange, 3)); e != nil {
		t.Fatal(e)
	}
	futureIndex := ((start + 2*MaxRange) / 60) % HistorySlots
	clock.now = time.Unix(start, 0)
	clock.waits = 0
	clock.limit = 2
	b.Collector.ReadHost = func() RawHost { return raw }
	if e := b.Run(context.Background()); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if h.rows[futureIndex].At != start+2*MaxRange {
		t.Fatal("future history erased")
	}
	r, e := b.Query(context.Background(), Request{Metric: MemoryUsed, From: start + 120, To: start + 120, Step: 60})
	if e != nil {
		t.Fatal(e)
	}
	requireValue(t, r.Series[0].Points[0].Observation, 5000000*1024)
}

func TestResponseSummariesKeepFailureAndUnsupportedMeaning(t *testing.T) {
	for _, tc := range []struct {
		points []Point
		status Status
		reason Reason
	}{
		{[]Point{{Observation: absent(Unavailable, AccessUnavailable)}}, Unavailable, AccessUnavailable},
		{[]Point{{Observation: absent(Unsupported, PlatformUnsupported)}, {Observation: absent(Missing, NoSample)}}, Unsupported, PlatformUnsupported},
	} {
		r := Response{Series: []Series{{Points: tc.points}}}
		summarize(&r)
		if r.Status != tc.status || r.Reason != tc.reason {
			t.Fatalf("wrong summary: %+v", r)
		}
	}
}

func TestBackwardClockDoesNotOverwriteOrFillDowntime(t *testing.T) {
	start := int64(1800000000)
	h := history(t, MaxRange)
	for _, at := range []int64{start, start + 600} {
		if e := h.Add(numericSample(at, 42)); e != nil {
			t.Fatal(e)
		}
	}
	for _, at := range []int64{start, start + 60, start + 600} {
		if e := h.Add(numericSample(at, 99)); !errors.Is(e, errBackwardsClock) {
			t.Fatal("rollback altered past", at, e)
		}
	}
	if h.rows[(start/60)%HistorySlots].Values[0].Value == nil || *h.rows[(start/60)%HistorySlots].Values[0].Value != 42 {
		t.Fatal("past overwritten")
	}
	if h.rows[((start+60)/60)%HistorySlots].At != 0 {
		t.Fatal("downtime filled")
	}
	if e := h.Add(numericSample(start+660, 43)); e != nil {
		t.Fatal("clock catch-up failed", e)
	}
}
