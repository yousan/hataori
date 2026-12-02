package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/forge"
)

// These variants mutate the captured projection; they are not live role captures.
func TestPermissionVerification(t *testing.T) {
	for _, tc := range []struct {
		name, permission, role string
		mutate                 func(map[string]any)
		status                 int
		want                   bool
	}{
		{name: "captured admin", want: true},
		{name: "write", permission: "write", role: "write", want: true},
		{name: "maintain", permission: "write", role: "maintain", want: true},
		{name: "read", permission: "read", role: "read"},
		{name: "triage", permission: "read", role: "triage"},
		{name: "none", permission: "none", role: "none"},
		{name: "unknown permission", permission: "future", role: "admin"},
		{name: "custom role", permission: "write", role: "custom-writer"},
		{name: "contradictory role", permission: "read", role: "admin"},
		{name: "missing role", mutate: func(m map[string]any) { delete(m, "role_name") }},
		{name: "missing permission", mutate: func(m map[string]any) { delete(m, "permission") }},
		{name: "missing user", mutate: func(m map[string]any) { delete(m, "user") }},
		{name: "wrong identity", mutate: func(m map[string]any) { m["user"].(map[string]any)["login"] = "someone-else" }},
		{name: "case insensitive identity", mutate: func(m map[string]any) { m["user"].(map[string]any)["login"] = "FIXTURE-OWNER" }, want: true},
		{name: "missing capability", mutate: func(m map[string]any) { delete(m["user"].(map[string]any), "permissions") }},
		{name: "false push", mutate: func(m map[string]any) { m["user"].(map[string]any)["permissions"].(map[string]any)["push"] = false }},
		{name: "null push", mutate: func(m map[string]any) { m["user"].(map[string]any)["permissions"].(map[string]any)["push"] = nil }},
		{name: "malformed push", mutate: func(m map[string]any) { m["user"].(map[string]any)["permissions"].(map[string]any)["push"] = "true" }},
		{name: "unauthorized", status: 401},
		{name: "forbidden", status: 403},
		{name: "not found", status: 404},
		{name: "rate limited", status: 429},
		{name: "server failure", status: 500},
		{name: "redirect", status: 302},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := captureFile(t, "permission")
			var m map[string]any
			if err := json.Unmarshal(cap.Body, &m); err != nil {
				t.Fatal(err)
			}
			if tc.permission != "" {
				m["permission"] = tc.permission
				m["role_name"] = tc.role
			}
			if tc.mutate != nil {
				tc.mutate(m)
			}
			cap.Body, _ = json.Marshal(m)
			if tc.status != 0 {
				cap.Status = tc.status
			}
			f := &fake{captures: map[string]capture{cap.Request: cap}}
			c := newClient("secret_marker", f)
			resolve := c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "repository"})
			a := forge.Author{Login: "fixture-owner", Write: true}
			resolve(&a)
			if a.Write != tc.want {
				t.Fatalf("Write=%v, want %v", a.Write, tc.want)
			}
			if len(f.requests) != 1 {
				t.Fatalf("requests=%d", len(f.requests))
			}
			q := f.requests[0]
			if q.Method != "GET" || q.URL.Host != "api.github.com" || q.URL.Path != "/repos/fixture/repository/collaborators/fixture-owner/permission" || q.URL.RawQuery != "" {
				t.Fatalf("unexpected permission request: %s %s", q.Method, q.URL)
			}
		})
	}
}

func TestPermissionReadLifetimeAndFailures(t *testing.T) {
	cap := captureFile(t, "permission")
	f := &fake{captures: map[string]capture{cap.Request: cap}}
	c := newClient("secret_marker", f)
	repo := forge.Repo{Owner: "fixture", Name: "repository"}
	resolve := c.authorResolver(context.Background(), repo)
	for _, login := range []string{"fixture-owner", "FIXTURE-OWNER"} {
		a := forge.Author{Login: login}
		resolve(&a)
		if !a.Write {
			t.Fatal("captured writer was withheld")
		}
	}
	if len(f.requests) != 1 {
		t.Fatal("duplicate author lookup in one read")
	}
	// Revocation must be observed in the next read, even with the same client.
	cap.Status = 404
	f.captures[cap.Request] = cap
	a := forge.Author{Login: "fixture-owner"}
	c.authorResolver(context.Background(), repo)(&a)
	if a.Write || len(f.requests) != 2 {
		t.Fatal("grant survived the read")
	}
	// A grant for one repository must not reach another repository.
	cap.Status = 200
	f.captures[cap.Request] = cap
	c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "other"})(&a)
	if a.Write {
		t.Fatal("grant crossed repository boundary")
	}
	// Transport failure, canceled calls, malformed identity and repository are closed.
	f.override = func(*http.Request) (*http.Response, error) { return nil, errors.New("secret_marker unavailable") }
	c.authorResolver(context.Background(), repo)(&a)
	if a.Write {
		t.Fatal("transport failure granted write")
	}
	before := len(f.requests)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.authorResolver(ctx, repo)(&a)
	if a.Write || len(f.requests) != before {
		t.Fatal("canceled verification made a request or granted write")
	}
	for _, login := range []string{"", "..", "a/b", "a?b", "a%2fb", "a#b", "a\\b", "a\nb"} {
		a := forge.Author{Login: login, Write: true}
		resolve(&a)
		if a.Write || len(f.requests) != before {
			t.Fatalf("invalid login %q escaped", login)
		}
	}
	c.authorResolver(context.Background(), forge.Repo{Owner: "..", Name: "invalid"})(&a)
	if a.Write || len(f.requests) != before {
		t.Fatal("invalid repository escaped")
	}
}

func TestAssociationDoesNotProveWrite(t *testing.T) {
	// The MEMBER value in this real comment capture is the original bypass.
	cap := captureFile(t, "issue-comments")
	var comments []comment
	if err := json.Unmarshal(cap.Body, &comments); err != nil {
		t.Fatal(err)
	}
	var member textAuthor
	for _, c := range comments {
		if c.Association == "MEMBER" {
			member = c.textAuthor
			break
		}
	}
	if member.User.Login == "" {
		t.Fatal("capture no longer contains a member")
	}
	for _, association := range []string{"MEMBER", "COLLABORATOR", "OWNER", "CONTRIBUTOR", "NONE", ""} {
		member.Association = association
		if member.author().Write {
			t.Errorf("%s alone asserted repository write permission", association)
		}
	}
}

func TestPermissionRequestsAreBoundedByDistinctReturnedAuthors(t *testing.T) {
	f := newFake(t)
	c := newClient("secret_marker", f)
	c.pageSize, c.pages = 5, 1
	_, err := c.Pulls(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, forge.All)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range f.requests {
		if !strings.Contains(r.URL.Path, "/collaborators/") {
			continue
		}
		if seen[r.URL.Path] {
			t.Fatal("duplicate verification request")
		}
		seen[r.URL.Path] = true
	}
	if len(seen) == 0 || len(seen) > 5 {
		t.Fatalf("permission request count %d", len(seen))
	}
}
