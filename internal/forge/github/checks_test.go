package github

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/forge"
)

const checksCommit = "d5c06cb04479eeacbbb9378ea26261b6be516320"
const advancedChecksCommit = "1111111111111111111111111111111111111111"

// These variants retain the recorded response shapes, changing only commit
// identity, page contents and pagination to exercise consistency invariants.
func checksResponse(t *testing.T, r *http.Request, sha string, empty, next bool) *http.Response {
	t.Helper()
	name := "ref-status"
	if strings.HasSuffix(r.URL.Path, "/check-runs") {
		name = "ref-check-runs"
	}
	c := captureFile(t, name)
	var body map[string]json.RawMessage
	if err := json.Unmarshal(c.Body, &body); err != nil {
		t.Fatal(err)
	}
	if name == "ref-status" {
		body["sha"], _ = json.Marshal(sha)
		if empty {
			body["statuses"] = json.RawMessage(`[]`)
		}
	} else {
		var runs []map[string]json.RawMessage
		if err := json.Unmarshal(body["check_runs"], &runs); err != nil {
			t.Fatal(err)
		}
		if empty {
			runs = runs[:0]
		} else {
			runs = runs[:1]
			runs[0]["head_sha"], _ = json.Marshal(sha)
		}
		body["check_runs"], _ = json.Marshal(runs)
		total := len(runs)
		if next {
			total++
		}
		body["total_count"], _ = json.Marshal(total)
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	if next {
		h.Set("Link", `<ignored>; rel="next"`)
	}
	return &http.Response{StatusCode: c.Status, Header: h, Body: io.NopCloser(bytes.NewReader(b)), Request: r}
}

func TestChecksPinsMovingRef(t *testing.T) {
	for _, tc := range []struct {
		name  string
		empty bool
		pages int
	}{
		{"between APIs", false, 1},
		{"between pages", false, 2},
		{"initial commit has no check runs", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			calls := 0
			f.override = func(r *http.Request) (*http.Response, error) {
				sha := checksCommit
				// The branch advances after the first read. Immutable reads keep A.
				if strings.Contains(r.URL.Path, "/commits/main/") && calls > 0 {
					sha = advancedChecksCommit
				}
				calls++
				isRun := strings.HasSuffix(r.URL.Path, "/check-runs")
				empty := isRun && tc.empty && sha == checksCommit
				next := isRun && !empty && tc.pages == 2 && r.URL.Query().Get("page") == "1"
				return checksResponse(t, r, sha, empty, next), nil
			}
			got, err := newClient("marker", f).Checks(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, "main")
			wantRuns := tc.pages
			if tc.empty {
				wantRuns = 0
			}
			if err != nil || got.Commit != checksCommit || got.State != "success" || len(got.Items.Items) != wantRuns+2 || got.Items.More {
				t.Fatalf("checks crossed a ref advance: %+v, %v", got, err)
			}
			if calls != tc.pages+1 {
				t.Fatalf("request count: got %d, want %d", calls, tc.pages+1)
			}
			for _, r := range f.requests[1:] {
				if !strings.Contains(r.URL.Path, "/commits/"+checksCommit+"/") {
					t.Errorf("read after resolution is not pinned: %s", r.URL.Path)
				}
			}
		})
	}
}

func TestChecksRefusesUnprovenCommit(t *testing.T) {
	for _, tc := range []struct {
		name, ref, statusSHA, runSHA string
		badPage                      string
	}{
		{"missing status SHA", "main", "", checksCommit, ""},
		{"short status SHA", "main", "abc", checksCommit, ""},
		{"unsafe status SHA", "main", "../other", checksCommit, ""},
		{"different requested commit", checksCommit, advancedChecksCommit, advancedChecksCommit, ""},
		{"different run commit", "main", checksCommit, advancedChecksCommit, "1"},
		{"missing run commit", "main", checksCommit, "", "1"},
		{"different second page commit", "main", checksCommit, advancedChecksCommit, "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.override = func(r *http.Request) (*http.Response, error) {
				sha := tc.statusSHA
				next := false
				if strings.HasSuffix(r.URL.Path, "/check-runs") {
					sha = checksCommit
					if r.URL.Query().Get("page") == tc.badPage {
						sha = tc.runSHA
					}
					next = tc.badPage == "2" && r.URL.Query().Get("page") == "1"
				}
				return checksResponse(t, r, sha, false, next), nil
			}
			got, err := newClient("marker", f).Checks(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, tc.ref)
			if err == nil || got.Commit != "" || got.State != "" || len(got.Items.Items) != 0 || got.Items.More {
				t.Fatalf("unproven result was not refused: %+v, %v", got, err)
			}
		})
	}
}

func TestChecksPreservesBoundsAndEmptyResults(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		pages, limit, wantRuns int
		empty, statusNext      bool
	}{
		{"page bound", 2, 300, 2, false, false},
		{"detail bound", 3, 1, 1, false, false},
		{"empty checks and statuses", 3, 300, 0, true, false},
		{"more statuses", 3, 300, 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.override = func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("per_page") != "100" {
					t.Errorf("page size changed: %s", r.URL.RawQuery)
				}
				isRun := strings.HasSuffix(r.URL.Path, "/check-runs")
				next := tc.statusNext
				if isRun {
					next = !tc.empty
				}
				return checksResponse(t, r, checksCommit, !isRun || tc.empty, next), nil
			}
			c := newClient("marker", f)
			c.pages, c.detailLimit = tc.pages, tc.limit
			got, err := c.Checks(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, "main")
			wantMore := !tc.empty || tc.statusNext
			if err != nil || got.Commit != checksCommit || got.State != "" || len(got.Items.Items) != tc.wantRuns || got.Items.More != wantMore {
				t.Fatalf("bounded/empty checks: %+v, %v", got, err)
			}
			wantRequests := tc.wantRuns + 1
			if tc.empty {
				wantRequests = 2
			}
			if len(f.requests) != wantRequests {
				t.Fatalf("request count: got %d, want %d", len(f.requests), wantRequests)
			}
		})
	}
}
