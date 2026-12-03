package adminmetrics

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
)

// NormalizePrometheusRange maps one already decoded query_range response body
// (the value json.Unmarshal produces for the whole object, so no network, file
// or history access happens here) onto the source Response for q.
//
// Each Prometheus instance label becomes one Series whose Host is that label, so
// every instance stays separately selectable. A non-empty q.Host keeps only that
// instance. Points cover the requested grid exactly like the builtin source:
// steps Prometheus left out are Missing, never zero.
//
// The result fails closed. A query error, an empty result and any malformed
// result (wrong shape, series without a unique instance label, more than
// MaxHosts instances, samples off the requested grid, unparsable values) give an
// unavailable Response with a short allowlisted Reason and no series. Server
// text, labels and values are never copied into the reason. A non-finite or
// negative sample becomes an unavailable point rather than a number. The error
// result is only for a request the planner would also refuse.
func NormalizePrometheusRange(q Request, decoded any) (Response, error) {
	r := Response{Metric: q.Metric, Unit: unit(q.Metric), Series: []Series{}}
	if validate(q) != nil || q.Metric == RunningThreads {
		return r, errPrometheusRequest
	}
	fail := func(reason Reason) (Response, error) {
		r.Series = []Series{}
		r.Status, r.Reason = Unavailable, reason
		return r, nil
	}
	doc, ok := decoded.(map[string]any)
	if !ok {
		return fail(ReadFailed)
	}
	if status, _ := doc["status"].(string); status != "success" {
		// "error" carries errorType/error text we deliberately drop.
		return fail(ReadFailed)
	}
	data, ok := doc["data"].(map[string]any)
	if !ok {
		return fail(ReadFailed)
	}
	if kind, _ := data["resultType"].(string); kind != "matrix" {
		return fail(ReadFailed)
	}
	items, ok := data["result"].([]any)
	if !ok {
		return fail(ReadFailed)
	}
	if len(items) == 0 {
		return fail(NoSample)
	}
	if len(items) > MaxHosts {
		return fail(ReadFailed)
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		host, points, ok := prometheusSeries(q, item)
		if !ok || seen[host] {
			return fail(ReadFailed)
		}
		seen[host] = true
		if q.Host == "" || q.Host == host {
			r.Series = append(r.Series, Series{Host: host, Points: points})
		}
	}
	if len(r.Series) == 0 {
		return fail(NoSample)
	}
	summarize(&r)
	return r, nil
}

var errPrometheusRequest = errors.New("invalid Prometheus result request")

func prometheusSeries(q Request, item any) (string, []Point, bool) {
	obj, ok := item.(map[string]any)
	if !ok {
		return "", nil, false
	}
	labels, ok := obj["metric"].(map[string]any)
	if !ok {
		return "", nil, false
	}
	host, ok := labels["instance"].(string)
	if !ok || host == "" || len(host) > 128 {
		return "", nil, false
	}
	samples, ok := obj["values"].([]any)
	if !ok || len(samples) > MaxPoints {
		return "", nil, false
	}
	byTime := make(map[int64]Observation, len(samples))
	last := int64(-1)
	for _, sample := range samples {
		pair, ok := sample.([]any)
		if !ok || len(pair) != 2 {
			return "", nil, false
		}
		at, ok := prometheusTimestamp(pair[0])
		text, isText := pair[1].(string)
		if !ok || !isText || at <= last || at < q.From || at > q.To || (at-q.From)%q.Step != 0 {
			return "", nil, false
		}
		n, err := strconv.ParseFloat(text, 64)
		if err != nil && !math.IsInf(n, 0) { // ParseFloat reports range errors with ±Inf
			return "", nil, false
		}
		last = at
		byTime[at] = value(n) // NaN, Inf and negatives become unavailable points
	}
	points := []Point{}
	for at := q.From; ; at += q.Step {
		o, found := byTime[at]
		if !found {
			o = absent(Missing, NoSample)
		}
		points = append(points, Point{At: at, Observation: o})
		if q.To-at < q.Step {
			break
		}
	}
	return host, points, true
}

// prometheusTimestamp accepts the whole-second Unix time of a grid step, as a
// JSON number or json.Number. Fractional or huge values are not on our grid.
func prometheusTimestamp(v any) (int64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if f != math.Trunc(f) || f < 0 || f > float64(math.MaxInt32)*1000 {
		return 0, false
	}
	return int64(f), true
}
