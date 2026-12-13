package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/workerproto"
)

// A worker removal whose check runs out of time while a remote sends its
// refs is refused with the reason and the remote, its address redacted,
// and an inspection says the same (#2212).
func TestWorkerRemovalTimeoutDuringRemoteFetchNamesRemote(t *testing.T) {
	f := newWorkspaceFixture(t)
	handle := f.clone()
	dir, err := f.r.ownedWorkspace(f.target, handle)
	if err != nil {
		t.Fatal(err)
	}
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
	u, err := url.Parse(srv.URL + "/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("someone", "secret")
	slow := u.String()
	f.git(dir, "remote", "set-url", "origin", slow)
	cfg := f.r.workspaceConfig
	cfg.ProofDestinations = append(append([]ProofDestination(nil), cfg.ProofDestinations...), ProofDestination{Address: slow, Machine: "proof-server", Path: "/repo.git", Independent: true})
	cfg.CheckTimeoutSeconds = 3
	if err := f.r.configureWorkspaces(cfg); err != nil {
		t.Fatal(err)
	}
	wants := []string{"timeout", "fetching every ref of remote origin", "http://***@127.0.0.1", "context deadline exceeded", "limit is 3s"}
	secret := func(what, s string) {
		t.Helper()
		if strings.Contains(s, "secret") || strings.Contains(s, "someone") {
			t.Errorf("%s shows the credentials: %s", what, s)
		}
	}

	reply := f.call(f.removal(handle))
	var rec workerproto.Receipt
	if reply.Kind != "reply" || json.Unmarshal(reply.Body, &rec) != nil || rec.State != "refused" || rec.Refusal == nil || rec.Refusal.Code != "proof_refused" {
		t.Fatalf("want a proof refusal: %s", reply.Body)
	}
	if asked.Load() == 0 {
		t.Fatalf("the check ran out of time before it asked the remote: %s", reply.Body)
	}
	for _, want := range wants {
		if !strings.Contains(rec.Refusal.Message, want) {
			t.Errorf("refusal %q does not say %q", rec.Refusal.Message, want)
		}
	}
	secret("receipt", string(reply.Body))
	if _, err := f.r.ownedWorkspace(f.target, handle); err != nil {
		t.Fatal("refused removal moved the workspace", err)
	}

	reply = f.call(f.request("inspect", "", &f.target, workerproto.Workspace{Workspace: handle}))
	var inspection workerproto.Inspection
	if reply.Kind != "reply" || json.Unmarshal(reply.Body, &inspection) != nil || inspection.Clean || len(inspection.Reasons) != 1 {
		t.Fatalf("want one inspection reason: %s", reply.Body)
	}
	for _, want := range wants {
		if !strings.Contains(inspection.Reasons[0], want) {
			t.Errorf("inspection reason %q does not say %q", inspection.Reasons[0], want)
		}
	}
	secret("inspection", string(reply.Body))
}

func TestBoundedRefusalTextFitsTheProtocol(t *testing.T) {
	long := strings.Repeat("é", maxRefusalText)
	got := bounded(long)
	if len(got) > maxRefusalText || !utf8.ValidString(got) || !strings.HasSuffix(got, "...") {
		t.Fatalf("bounded text has %d bytes, valid %v: %q", len(got), utf8.ValidString(got), got)
	}
	if short := "timeout: slow"; bounded(short) != short {
		t.Fatalf("short text changed: %q", bounded(short))
	}
}
