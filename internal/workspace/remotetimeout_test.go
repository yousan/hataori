package workspace

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A check that runs out of time while a remote is sending its refs says
// so, and names the remote with its address redacted (#1883).
func TestCheckTimeoutDuringRemoteFetchNamesRemote(t *testing.T) {
	x := newRemoval(t)
	var asked atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() { close(release); srv.Close() }()
	slow := strings.Replace(srv.URL, "http://", "http://someone:secret@", 1) + "/repo.git"
	x.git(x.clone, "remote", "set-url", "origin", slow)
	x.r.Timeout = 3 * time.Second

	err := x.check()
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Reason != Timeout {
		t.Fatalf("got %v, want a timeout refusal", err)
	}
	if asked.Load() == 0 {
		t.Fatalf("the check ran out of time before it asked the remote: %v", err)
	}
	for _, want := range []string{"fetching every ref of remote origin", "http://***@127.0.0.1", "context deadline exceeded", "limit is 3s"} {
		if !strings.Contains(ref.Detail, want) {
			t.Errorf("detail %q does not say %q", ref.Detail, want)
		}
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "someone") {
		t.Errorf("refusal shows the password: %v", err)
	}
	if ref.Repo != "" {
		t.Errorf("repo %q, want the workspace's own", ref.Repo)
	}
}
