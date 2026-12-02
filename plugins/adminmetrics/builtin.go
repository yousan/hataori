package adminmetrics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type Settings struct {
	Source        string `json:"source"`
	Interval      int64  `json:"sampling_interval_seconds"`
	Retention     int64  `json:"retention_seconds"`
	DataDirectory string `json:"data_directory"`
}

func ReadSettings(r io.Reader) (Settings, error) {
	s := Settings{Source: "builtin", Interval: 60, Retention: MaxRange}
	d := json.NewDecoder(io.LimitReader(r, 65537))
	d.DisallowUnknownFields()
	if e := d.Decode(&s); e != nil {
		return s, errors.New("invalid metrics settings")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return s, errors.New("invalid metrics settings")
	}
	if s.Source != "builtin" || s.Interval < 60 || s.Interval > 3600 || s.Interval%60 != 0 || s.Retention < s.Interval || s.Retention > MaxRange || s.DataDirectory == "" {
		return s, errors.New("invalid metrics settings")
	}
	return s, nil
}

type Clock interface {
	Now() time.Time
	Wait(context.Context, time.Duration) error
}
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }
func (RealClock) Wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type Builtin struct {
	History   *History
	Collector *Collector
	Clock     Clock
}

// Run samples on UTC interval boundaries. A tick delayed by >5s is not backfilled.
// Recovery starts at the next boundary, so downtime and stalled reads stay gaps.
func (b *Builtin) Run(ctx context.Context) error {
	interval := b.History.interval
	if e := b.History.Prune(b.Clock.Now().Unix()); e != nil {
		return e
	}
	for {
		now := b.Clock.Now()
		next := time.Unix((now.Unix()/interval+1)*interval, 0)
		if e := b.Clock.Wait(ctx, next.Sub(now)); e != nil {
			return e
		}
		actual := b.Clock.Now()
		if actual.Before(next) || actual.Sub(next) > 5*time.Second {
			if e := b.History.Prune(actual.Unix()); e != nil {
				return e
			}
			continue
		}
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		s := b.Collector.Sample(readCtx, actual)
		cancel()
		finished := b.Clock.Now()
		if finished.Before(next) || finished.Sub(next) > 5*time.Second {
			if e := b.History.Prune(finished.Unix()); e != nil {
				return e
			}
			continue
		}
		s.At = next.Unix()
		if e := b.History.Add(s); e != nil {
			if errors.Is(e, errBackwardsClock) {
				if e := b.History.Prune(finished.Unix()); e != nil {
					return e
				}
				continue
			}
			return e
		}
	}
}
func (b *Builtin) Query(ctx context.Context, q Request) (Response, error) {
	r := Response{Metric: q.Metric, Unit: unit(q.Metric), Series: []Series{}}
	if e := validate(q); e != nil {
		return r, e
	}
	host := "local"
	if q.Metric == RunningThreads {
		host = "hataori"
	}
	if q.Host != "" && q.Host != host {
		r.Status = Unavailable
		r.Reason = NoSample
		return r, nil
	}
	var visible [32]byte
	allowed := true
	if q.Metric == RunningThreads {
		_, k := readThreads(ctx, b.Collector.Threads)
		visible = k
		allowed = k != [32]byte{}
	}
	now := b.Clock.Now().Unix()
	h := b.History
	h.mu.Lock()
	defer h.mu.Unlock()
	s := Series{Host: host, Points: []Point{}}
	for at := q.From; at <= q.To; {
		o := absent(Missing, NoSample)
		if at >= now-h.retention && at <= now && at%h.interval == 0 {
			row := h.rows[(at/h.interval)%HistorySlots]
			if row.At == at {
				o = row.Values[metricIndex(q.Metric)]
				if q.Metric == RunningThreads && row.Visibility != visible {
					o = absent(Missing, VisibilityChanged)
				}
			}
		}
		if !allowed {
			o = absent(Unavailable, AccessUnavailable)
		}
		if o.Value != nil {
			o = value(*o.Value)
		}
		s.Points = append(s.Points, Point{At: at, Observation: o})
		if q.To-at < q.Step {
			break
		}
		at += q.Step
	}
	r.Series = append(r.Series, s)
	summarize(&r)
	return r, nil
}
