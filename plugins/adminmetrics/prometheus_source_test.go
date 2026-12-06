package adminmetrics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testBearer   = "bearer-secret-value"
	testPassword = "password-secret-value"
)

func fakeSecrets(t *testing.T) func(string) ([]byte, error) {
	files := map[string]string{"token": testBearer + "\n", "user": "operator", "pass": testPassword}
	return func(name string) ([]byte, error) {
		if v, ok := files[name]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("missing " + name)
	}
}

// fakePrometheus records every request it receives and answers with fn.
type fakePrometheus struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
	forms    []map[string][]string
}

func (f *fakePrometheus) got() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

func (f *fakePrometheus) gotForms() []map[string][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string][]string(nil), f.forms...)
}

func newFakePrometheus(t *testing.T, fn http.HandlerFunc) *fakePrometheus {
	f := &fakePrometheus{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		f.requests = append(f.requests, r)
		f.forms = append(f.forms, r.PostForm)
		f.mu.Unlock()
		fn(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func serveFixture(t *testing.T, name string) http.HandlerFunc {
	b, err := os.ReadFile("testdata/prometheus-range-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, r *http.Request) { w.Write(b) }
}

func newSource(t *testing.T, f *fakePrometheus, mutate func(*PrometheusSettings)) *PrometheusSource {
	t.Helper()
	s := PrometheusSettings{BaseURL: f.URL, TimeoutSeconds: 7, BearerTokenFile: "token"}
	if mutate != nil {
		mutate(&s)
	}
	src, err := NewPrometheusSource(s, PrometheusPlanSettings{MountPoint: "/data"}, fakeSecrets(t), f.Client())
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestPrometheusSourceSendsPlannedQuery(t *testing.T) {
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, nil)
	r, err := src.Query(context.Background(), Request{Metric: CPU, From: 1000, To: 1120, Step: 60})
	if err != nil || r.Status != OK || len(r.Series) != 2 || r.Series[0].Host != "node-a:9100" || r.Series[1].Host != "node-b:9100" {
		t.Fatalf("%+v, %v", r, err)
	}
	if len(f.got()) != 1 {
		t.Fatalf("requests: %d", len(f.got()))
	}
	req, form := f.got()[0], f.gotForms()[0]
	if req.Method != http.MethodPost || req.URL.Path != "/api/v1/query_range" || req.URL.RawQuery != "" {
		t.Fatalf("request: %s %s", req.Method, req.URL)
	}
	want := map[string][]string{
		"query":   {`100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`},
		"start":   {"1000"},
		"end":     {"1120"},
		"step":    {"60"},
		"timeout": {"7s"},
	}
	if !reflect.DeepEqual(map[string][]string(form), want) {
		t.Fatalf("form: %v", form)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer "+testBearer {
		t.Fatalf("authorization: %q", got)
	}
}

func TestPrometheusSourceChoosesStepAndSelectsHost(t *testing.T) {
	f := newFakePrometheus(t, func(w http.ResponseWriter, r *http.Request) {
		// Answer on the grid the server was asked for.
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[` +
			`{"metric":{"instance":"a"},"values":[[0,"1"],[1,"2"]]},{"metric":{"instance":"b"},"values":[[0,"3"]]}]}}`))
	})
	src := newSource(t, f, nil)
	r, err := src.Query(context.Background(), Request{Metric: Load, From: 0, To: 1, Host: "b"})
	if err != nil || r.Status != Partial || len(r.Series) != 1 || r.Series[0].Host != "b" || len(r.Series[0].Points) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	if f.gotForms()[0]["step"][0] != "1" || f.gotForms()[0]["query"][0] != "node_load1" {
		t.Fatalf("form: %v", f.gotForms()[0])
	}
	// A larger window picks a coarser automatic step, and the grid follows it.
	f2 := newFakePrometheus(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"instance":"a"},"values":[[0,"1"],[591,"2"]]}]}}`))
	})
	r, err = newSource(t, f2, nil).Query(context.Background(), Request{Metric: Load, From: 0, To: MaxRange})
	if err != nil || f2.gotForms()[0]["step"][0] != "591" || r.Status != Partial || len(r.Series[0].Points) != MaxPoints || *r.Series[0].Points[1].Value != 2 || r.Series[0].Points[1].At != 591 {
		t.Fatalf("step: %v, %+v, %v", f2.gotForms(), r.Status, err)
	}
}

func TestPrometheusSourceBasicAuthAndBasePath(t *testing.T) {
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, func(s *PrometheusSettings) {
		s.BaseURL += "/prefix/"
		s.BearerTokenFile = ""
		s.BasicUsernameFile, s.BasicPasswordFile = "user", "pass"
	})
	if r, err := src.Query(context.Background(), promRequest); err != nil || r.Status != OK {
		t.Fatalf("%+v, %v", r, err)
	}
	req := f.got()[0]
	u, p, ok := req.BasicAuth()
	if req.URL.Path != "/prefix/api/v1/query_range" || !ok || u != "operator" || p != testPassword || strings.Contains(req.Header.Get("Authorization"), "Bearer") {
		t.Fatalf("%s %q %q %v", req.URL.Path, u, p, ok)
	}
}

func TestPrometheusSourceWithoutCredentialsSendsNone(t *testing.T) {
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, func(s *PrometheusSettings) { s.BearerTokenFile = "" })
	if r, err := src.Query(context.Background(), promRequest); err != nil || r.Status != OK || f.got()[0].Header.Get("Authorization") != "" {
		t.Fatalf("%+v, %v, %q", r, err, f.got()[0].Header.Get("Authorization"))
	}
}

func assertUnavailable(t *testing.T, r Response, err error, reason Reason) {
	t.Helper()
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if r.Status != Unavailable || r.Reason != reason || r.Series == nil || len(r.Series) != 0 {
		t.Fatalf("want unavailable/%s with no series: %+v", reason, r)
	}
	b, _ := json.Marshal(r)
	for _, secret := range []string{testBearer, testPassword, "operator", "127.0.0.1", "leaked-server-text"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("response contains %q: %s", secret, b)
		}
	}
}

func TestPrometheusSourceFailuresAreUnavailable(t *testing.T) {
	echo := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			// Servers and proxies do echo what they were sent.
			w.Write([]byte(`{"status":"error","errorType":"x","error":"leaked-server-text ` + r.Header.Get("Authorization") + `"}`))
		}
	}
	for _, tt := range []struct {
		name   string
		h      http.HandlerFunc
		reason Reason
	}{
		{"unauthorized", echo(401), AccessUnavailable},
		{"forbidden", echo(403), AccessUnavailable},
		{"query error", echo(422), ReadFailed},
		{"server error", echo(503), ReadFailed},
		{"valid body with failing status", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			serveFixture(t, "success")(w, r)
		}, ReadFailed},
		{"error status with 200", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"status":"error","error":"leaked-server-text"}`))
		}, ReadFailed},
		{"empty result", serveFixture(t, "empty"), NoSample},
		{"malformed", serveFixture(t, "bad-value"), ReadFailed},
		{"not json", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>leaked-server-text")) }, ReadFailed},
		{"trailing data", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}} {}`))
		}, ReadFailed},
		{"oversized", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"status":"success","pad":"` + strings.Repeat("x", maxPrometheusBody) + `"}`))
		}, ReadFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePrometheus(t, tt.h)
			r, err := newSource(t, f, nil).Query(context.Background(), promRequest)
			assertUnavailable(t, r, err, tt.reason)
		})
	}
}

func TestPrometheusSourceUnreachable(t *testing.T) {
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, nil)
	f.Close()
	r, err := src.Query(context.Background(), promRequest)
	assertUnavailable(t, r, err, ReadFailed)
}

func TestPrometheusSourceTimeout(t *testing.T) {
	release := make(chan struct{})
	f := newFakePrometheus(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	src := newSource(t, f, func(s *PrometheusSettings) { s.TimeoutSeconds = 1 })
	start := time.Now()
	r, err := src.Query(context.Background(), promRequest)
	assertUnavailable(t, r, err, ReadFailed)
	if d := time.Since(start); d < 900*time.Millisecond || d > 5*time.Second {
		t.Fatalf("timeout took %v", d)
	}
}

func TestPrometheusSourceDoesNotFollowRedirects(t *testing.T) {
	other := newFakePrometheus(t, serveFixture(t, "success"))
	f := newFakePrometheus(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/v1/query_range", http.StatusTemporaryRedirect)
	})
	r, err := newSource(t, f, nil).Query(context.Background(), promRequest)
	assertUnavailable(t, r, err, ReadFailed)
	if len(other.got()) != 0 {
		t.Fatalf("followed redirect with credentials: %d requests", len(other.got()))
	}
}

func TestPrometheusSourceRefusesBadInputs(t *testing.T) {
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, nil)
	for _, q := range []Request{
		{Metric: RunningThreads, From: 0, To: 10, Step: 1},
		{Metric: CPU, From: 10, To: 0, Step: 1},
	} {
		if _, err := src.Query(context.Background(), q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	if len(f.got()) != 0 {
		t.Fatalf("refused request still reached the server")
	}
	// Settings and credentials fail at construction with no secret in the error.
	_, err := NewPrometheusSource(PrometheusSettings{BaseURL: f.URL, TimeoutSeconds: 7, BearerTokenFile: "absent"}, PrometheusPlanSettings{}, fakeSecrets(t), nil)
	if err == nil || strings.Contains(err.Error(), "absent") {
		t.Fatalf("missing credential: %v", err)
	}
	if _, err := NewPrometheusSource(PrometheusSettings{BaseURL: "ftp://x", TimeoutSeconds: 7}, PrometheusPlanSettings{}, nil, nil); err == nil {
		t.Fatal("accepted invalid settings")
	}
}

// Selecting this source must leave no metric history behind: the type holds no
// History, and a query run with every writable location redirected to an empty
// directory leaves it empty.
func TestPrometheusSourceKeepsNoLocalHistory(t *testing.T) {
	for i := 0; i < reflect.TypeFor[PrometheusSource]().NumField(); i++ {
		if f := reflect.TypeFor[PrometheusSource]().Field(i); strings.Contains(f.Type.String(), "History") {
			t.Fatalf("field %s holds history", f.Name)
		}
	}
	f := newFakePrometheus(t, serveFixture(t, "success"))
	src := newSource(t, f, nil)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Chdir(dir)
	for i := 0; i < 3; i++ {
		if r, err := src.Query(context.Background(), promRequest); err != nil || r.Status != OK {
			t.Fatalf("%+v, %v", r, err)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("wrote %v, %v", entries, err)
	}
}
