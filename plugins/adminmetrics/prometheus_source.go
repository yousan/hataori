package adminmetrics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxPrometheusBody bounds what one query_range answer may cost in memory. The
// largest legitimate answer (MaxHosts series of MaxPoints samples) is far below.
const maxPrometheusBody = 4 << 20

// PrometheusSource answers Source queries from a Prometheus server's HTTP API.
// History stays in Prometheus: the type has no History, opens no files and keeps
// no samples between calls.
//
// Every failure of the server, network, credentials or answer becomes an
// unavailable Response with an allowlisted Reason. Nothing from an error, a
// response body or a header is copied into a Response or a returned error, so
// credentials and server text cannot leak through it.
type PrometheusSource struct {
	baseURL     *url.URL
	timeout     time.Duration
	plan        PrometheusPlanSettings
	credentials PrometheusCredentials
	client      *http.Client
}

var _ Source = (*PrometheusSource)(nil)

// NewPrometheusSource validates the settings and resolves credential references
// through read (see ResolvePrometheusCredentials; it must be confined to the
// config directory). Credentials are read once here. client may be nil; a copy
// is used with redirects disabled so a credential is never sent elsewhere, and
// with the configured timeout.
func NewPrometheusSource(s PrometheusSettings, plan PrometheusPlanSettings, read func(string) ([]byte, error), client *http.Client) (*PrometheusSource, error) {
	if s.Validate() != nil {
		return nil, errPrometheusSettings
	}
	credentials, err := ResolvePrometheusCredentials(s, read)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(s.BaseURL)
	if err != nil {
		return nil, errPrometheusSettings
	}
	c := http.Client{}
	if client != nil {
		c = *client
	}
	c.Timeout = s.Timeout()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &PrometheusSource{baseURL: base, timeout: s.Timeout(), plan: plan, credentials: credentials, client: &c}, nil
}

// Query plans one bounded query_range request, sends it and normalizes the
// answer. The error result is only for a request the planner refuses; a server
// problem is an unavailable Response with a nil error.
func (p *PrometheusSource) Query(ctx context.Context, q Request) (Response, error) {
	plan, err := PlanPrometheusQuery(q, p.plan)
	if err != nil {
		return Response{Metric: q.Metric, Unit: unit(q.Metric), Series: []Series{}}, err
	}
	fail := func(reason Reason) (Response, error) {
		return Response{Metric: q.Metric, Unit: unit(q.Metric), Series: []Series{}, Status: Unavailable, Reason: reason}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	form := url.Values{
		"query":   {plan.Query},
		"start":   {strconv.FormatInt(plan.Request.From, 10)},
		"end":     {strconv.FormatInt(plan.Request.To, 10)},
		"step":    {strconv.FormatInt(plan.Request.Step, 10)},
		"timeout": {strconv.FormatInt(int64(p.timeout/time.Second), 10) + "s"},
	}
	endpoint := *p.baseURL
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/") + "/api/v1/query_range"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return fail(ReadFailed)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if token := p.credentials.BearerToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else if user, password := p.credentials.BasicAuth(); user != "" {
		req.SetBasicAuth(user, password)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return fail(ReadFailed) // never wrap err: it carries the URL
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fail(AccessUnavailable)
	case resp.StatusCode != http.StatusOK:
		// Prometheus answers query errors with 4xx/5xx and an error body; both
		// are the same short reason here.
		return fail(ReadFailed)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPrometheusBody+1))
	if err != nil || len(body) > maxPrometheusBody {
		return fail(ReadFailed)
	}
	var decoded any
	d := json.NewDecoder(strings.NewReader(string(body)))
	if d.Decode(&decoded) != nil {
		return fail(ReadFailed)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return fail(ReadFailed)
	}
	// The planned request, not q, carries the step the grid was built with.
	return NormalizePrometheusRange(plan.Request, decoded)
}
