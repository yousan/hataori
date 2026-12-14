package report

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

func TestTrackerAllowlistAndTransport(t *testing.T) {
	var calls atomic.Int32
	var sent []byte
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/prefix/api/42/store/" || r.Header.Get("X-Sentry-Auth") != "Sentry sentry_version=7, sentry_key=fixture-key" {
			t.Errorf("unexpected request metadata")
		}
		sent, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL + "/prefix/42")
	u.User = url.User("fixture-key")
	tracker, err := NewTracker(u.String())
	if err != nil {
		t.Fatal(err)
	}
	tracker.Transport = server.Client().Transport
	d := Build(Failure{Operation: "start", From: "creating", Reason: "crashed /fixture/private", At: time.Now()}, agent.ReportIdentity{Name: "fake", Version: "1.2.3"}, nil)
	d = WithSummary(d, "crashed /fixture/private https://fixture.invalid/private", nil)
	d.URL = "url-marker"
	d.Markdown = "markdown-marker"
	body, err := Event(d, "group-fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	if err := tracker.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || string(sent) != string(body) {
		t.Fatal("not exactly one unchanged event")
	}
	var event map[string]json.RawMessage
	if err := json.Unmarshal(sent, &event); err != nil {
		t.Fatal(err)
	}
	if len(event) != 5 {
		t.Fatalf("unexpected fields: %s", sent)
	}
	for _, key := range []string{"event_id", "message", "tags", "fingerprint", "extra"} {
		if event[key] == nil {
			t.Fatalf("missing %s", key)
		}
	}
	for _, marker := range []string{"url-marker", "markdown-marker", "/fixture/private", "fixture.invalid", "fixture-key", server.URL} {
		if strings.Contains(string(sent), marker) {
			t.Fatalf("leaked %s", marker)
		}
	}
	var e TrackerEvent
	if err := json.Unmarshal(sent, &e); err != nil {
		t.Fatal(err)
	}
	if e.Message != d.Title+"\n"+d.Reason || e.Extra.Summary != TrackerSummary(d, d.Summary) || e.Extra.Date != d.Date || e.Extra.State != d.State || e.Tags.CLIVersion != "1.2.3" || e.Tags.OS != d.OS || e.Tags.Architecture != d.Architecture || e.Tags.Version != d.Version || e.Tags.Adapter != d.Adapter || e.Tags.Operation != d.Operation || len(e.Fingerprint) != 1 || e.Fingerprint[0] != "group-fingerprint" || len(e.EventID) != 32 {
		t.Fatalf("wrong allowlist: %s", sent)
	}
}

func TestTrackerDefaultAndInvalidDestinations(t *testing.T) {
	tracker, err := NewTracker("")
	if err != nil || tracker != nil {
		t.Fatal("default is not disabled")
	}
	for _, dsn := range []string{"http://fixture-key@tracker.invalid/1", "https://tracker.invalid/1", "https://fixture-key:secret@tracker.invalid/1", "https://fixture-key@tracker.invalid/not-project", "https://fixture-key@tracker.invalid/1?secret=value", "https://fixture-key@tracker.invalid/1#secret", "https://fixture-key@tracker.invalid/../1", "https://fixture-key@tracker.invalid/%31"} {
		_, err := NewTracker(dsn)
		if err == nil || strings.Contains(err.Error(), "fixture-key") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("accepted or disclosed invalid destination: %v", err)
		}
	}
}

func TestTrackerNeverRedirectsOrRetries(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", "https://must-not-contact.invalid/")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL + "/1")
	u.User = url.User("fixture-key")
	tracker, _ := NewTracker(u.String())
	tracker.Transport = server.Client().Transport
	if err := tracker.Send(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("redirect counted as delivery")
	}
	if calls.Load() != 1 {
		t.Fatal("retried")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tracker.Send(ctx, []byte(`{}`)); err == nil {
		t.Fatal("cancelled send succeeded")
	}
	if calls.Load() != 1 {
		t.Fatal("sent after cancellation")
	}
}

// The redirect target is a second reachable server that confirms delivery, so
// a followed redirect would both reach it and make Send succeed. Go's client
// follows a 302 as a GET that keeps X-Sentry-Auth on a host change. A 307 is
// also held back by the non-rewindable body; it stays here so that a change to
// either defence alone is still covered by the other case.
func TestTrackerDoesNotFollowRedirectToReachableHost(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var targetCalls atomic.Int32
			target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetCalls.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer target.Close()
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", target.URL+"/api/1/store/")
				w.WriteHeader(status)
			}))
			defer server.Close()
			u, _ := url.Parse(server.URL + "/1")
			u.User = url.User("fixture-key")
			tracker, err := NewTracker(u.String())
			if err != nil {
				t.Fatal(err)
			}
			// Both httptest servers share one certificate, so this transport
			// trusts the target too: only the redirect guard keeps it away.
			tracker.Transport = server.Client().Transport
			if err := tracker.Send(context.Background(), []byte(`{}`)); err == nil {
				t.Error("redirect counted as delivery")
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("destination received %d requests, want 1", n)
			}
			if n := targetCalls.Load(); n != 0 {
				t.Errorf("redirect target received %d requests", n)
			}
		})
	}
}
