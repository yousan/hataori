package supervisor

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/forge"
	"github.com/yousan/hataori/internal/forge/github"
)

// TestForgeVerifiedPermissions exercises the real adapter and Reads together:
// association is not repository permission, and rejected text must not survive
// serialization of the answer that reaches the supervisor.
func TestForgeVerifiedPermissions(t *testing.T) {
	// No parallelism: github.New clones http.DefaultTransport. Each case restores
	// it after routing the real API origin exclusively to its local TLS server.
	for _, tc := range []struct {
		name, association, permission, role, failure string
		trusted, write                               bool
	}{
		{name: "read-only member", association: "MEMBER", permission: "read", role: "read"},
		{name: "read collaborator", association: "COLLABORATOR", permission: "read", role: "read"},
		{name: "triage collaborator", association: "COLLABORATOR", permission: "read", role: "triage"},
		{name: "owner without verification", association: "OWNER", failure: "not-found"},
		{name: "verified write", association: "NONE", permission: "write", role: "write", write: true},
		{name: "verified maintain", association: "NONE", permission: "write", role: "maintain", write: true},
		{name: "verified admin", association: "NONE", permission: "admin", role: "admin", write: true},
		{name: "explicit trust is case insensitive", association: "NONE", failure: "not-found", trusted: true},
		{name: "explicit trust with read permission", association: "MEMBER", permission: "read", role: "read", trusted: true},
		{name: "permission forbidden", association: "MEMBER", failure: "forbidden"},
		{name: "permission rate limited", association: "COLLABORATOR", failure: "rate-limited"},
		{name: "malformed permission", association: "OWNER", failure: "malformed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const login = "fixture-reader"
			routes, markers := forgePermissionTextVariants(t, login, tc.association)
			permission := forgePermissionCapture(t, "permission")
			var body map[string]any
			if err := json.Unmarshal(permission.Body, &body); err != nil {
				t.Fatal(err)
			}
			// These are explicit invariant variants of the captured projection,
			// not claims that these roles were captured from live accounts.
			body["permission"], body["role_name"] = tc.permission, tc.role
			user := body["user"].(map[string]any)
			user["login"] = login
			capabilities := user["permissions"].(map[string]any)
			for name := range capabilities {
				capabilities[name] = false
			}
			capabilities["pull"], capabilities["push"] = true, tc.write
			permission.Body = forgePermissionJSON(t, body)
			switch tc.failure {
			case "not-found", "forbidden":
				permission = forgePermissionCapture(t, "not-found")
				if tc.failure == "forbidden" {
					permission.Status = http.StatusForbidden
				}
			case "rate-limited":
				permission = forgePermissionCapture(t, "rate-limited")
			case "malformed":
				permission.Body = permission.Body[:len(permission.Body)/2]
			}
			routes["/repos/cli/cli/collaborators/"+login+"/permission"] = permission
			f := forgePermissionAdapter(t, routes)
			var trusted []string
			if tc.trusted {
				trusted = []string{strings.ToUpper(login)}
			}
			api := Reads(nil, "fixture-scope", []Repo{{Address: "https://github.com/cli/cli.git", Forge: "cli/cli"}},
				map[string]forge.Forge{github.Name: f}, trusted, nil, slog.New(slog.DiscardHandler))
			for _, read := range []struct {
				kind   string
				number int
			}{
				{control.ForgeReadIssues, 0}, {control.ForgeReadIssue, 15104},
				{control.ForgeReadPulls, 0}, {control.ForgeReadPull, 14910},
			} {
				t.Run(read.kind, func(t *testing.T) {
					answer, err := api.Forge(context.Background(), control.ForgeRequest{Repo: "cli/cli", Read: read.kind, Number: read.number, State: control.ForgeAll})
					if err != nil {
						t.Fatal(err)
					}
					serialized := forgePermissionJSON(t, answer)
					show := tc.write || tc.trusted
					for _, marker := range markers[read.kind] {
						if got := strings.Contains(string(serialized), marker); got != show {
							t.Errorf("serialized %s marker present = %t, want %t", marker, got, show)
						}
					}
					var decoded any
					if err := json.Unmarshal(serialized, &decoded); err != nil {
						t.Fatal(err)
					}
					forgePermissionAuthors(t, decoded, login, tc.write, !show)
				})
			}
		})
	}
}

type forgePermissionResponse struct {
	Status int               `json:"status"`
	Body   json.RawMessage   `json:"body"`
	Header map[string]string `json:"headers"`
}

func forgePermissionCapture(t *testing.T, name string) forgePermissionResponse {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "forge", "github", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var capture forgePermissionResponse
	if err := json.Unmarshal(b, &capture); err != nil {
		t.Fatal(err)
	}
	return capture
}

func forgePermissionJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func forgePermissionTextVariants(t *testing.T, login, association string) (map[string]forgePermissionResponse, map[string][]string) {
	t.Helper()
	routes := make(map[string]forgePermissionResponse)
	markers := make(map[string][]string)
	for _, source := range []struct {
		capture, path, read, prefix string
		fields                      []string
	}{
		{"issues-page-2", "/issues", control.ForgeReadIssues, "issue-list", []string{"title"}},
		{"issue", "/issues/15104", control.ForgeReadIssue, "issue", []string{"title", "body"}},
		{"issue-comments", "/issues/15104/comments", control.ForgeReadIssue, "issue-comment", []string{"body"}},
		{"pulls", "/pulls", control.ForgeReadPulls, "pull-list", []string{"title"}},
		{"pull", "/pulls/14910", control.ForgeReadPull, "pull", []string{"title", "body"}},
		// The captured pull has no conversation comments. Reuse captured issue
		// comments as an explicit populated-conversation invariant variant.
		{"issue-comments", "/issues/14910/comments", control.ForgeReadPull, "pull-comment", []string{"body"}},
		{"pull-reviews", "/pulls/14910/reviews", control.ForgeReadPull, "review", []string{"body"}},
		{"pull-review-comments", "/pulls/14910/comments", control.ForgeReadPull, "review-comment", []string{"body"}},
	} {
		capture := forgePermissionCapture(t, source.capture)
		var body any
		if err := json.Unmarshal(capture.Body, &body); err != nil {
			t.Fatal(err)
		}
		items, list := body.([]any)
		if !list {
			items = []any{body}
		}
		var kept []any
		for _, raw := range items {
			item := raw.(map[string]any)
			if _, pull := item["pull_request"]; pull {
				continue
			}
			item["user"].(map[string]any)["login"] = login
			item["author_association"] = association
			for _, field := range source.fields {
				marker := "permission-regression-" + source.prefix + "-" + strconv.Itoa(len(kept)) + "-" + field
				item[field] = marker
				markers[source.read] = append(markers[source.read], marker)
			}
			kept = append(kept, item)
		}
		if len(kept) == 0 {
			t.Fatalf("%s has no authored items", source.capture)
		}
		if list {
			body = kept
		}
		capture.Body = forgePermissionJSON(t, body)
		// These variants expose one bounded page, independent of the captured
		// list's repository, page size and next-page link.
		capture.Header = nil
		routes["/repos/cli/cli"+source.path] = capture
	}
	// Pull's required auxiliary reads use the captures unchanged. This test
	// makes no assertions about Checks; its permission contract is separate.
	for path, name := range map[string]string{
		"/pulls/14910/files": "pull-files",
		"/commits/6a79004e03cf5efc85a8d27dca55937e745f8b20/check-runs": "pull-check-runs",
		"/commits/6a79004e03cf5efc85a8d27dca55937e745f8b20/status":     "pull-status",
	} {
		routes["/repos/cli/cli"+path] = forgePermissionCapture(t, name)
	}
	return routes, markers
}

func forgePermissionAdapter(t *testing.T, routes map[string]forgePermissionResponse) forge.Forge {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer fixture_credential" {
			t.Error("unexpected GitHub adapter request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		capture, ok := routes[r.URL.Path]
		if !ok {
			t.Errorf("uncaptured API path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for key, value := range capture.Header {
			w.Header().Set(key, value)
		}
		w.WriteHeader(capture.Status)
		_, _ = w.Write(capture.Body)
	}))
	t.Cleanup(server.Close)
	trust := x509.NewCertPool()
	trust.AddCert(server.Certificate())
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	transport.TLSClientConfig = &tls.Config{RootCAs: trust, ServerName: server.Certificate().DNSNames[0]}
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = original
		transport.CloseIdleConnections()
	})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "credential"), []byte("fixture_credential"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	f, err := github.New(root, []byte(`{"token_file":"credential"}`))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func forgePermissionAuthors(t *testing.T, value any, login string, write, withheld bool) {
	t.Helper()
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			forgePermissionAuthors(t, item, login, write, withheld)
		}
	case map[string]any:
		if author, ok := value["author"].(map[string]any); ok {
			gotWrite, _ := author["write"].(bool)
			gotWithheld, _ := value["withheld"].(bool)
			if author["login"] != login || gotWrite != write || gotWithheld != withheld {
				t.Errorf("author = %v, withheld = %t; want login %s, write %t, withheld %t", author, gotWithheld, login, write, withheld)
			}
		}
		for _, item := range value {
			forgePermissionAuthors(t, item, login, write, withheld)
		}
	}
}

func TestUnverifiedPermissionWording(t *testing.T) {
	a := control.ForgeAuthor{Login: "maintainer"}
	if got := who(a); got != "maintainer (write access not verified)" {
		t.Fatalf("unverified author: %s", got)
	}
	if got := withheld(a, "Body"); got != "(Body withheld: write access not verified for maintainer in the repository, and this channel does not trust them.)" {
		t.Fatalf("withheld explanation: %s", got)
	}
}
