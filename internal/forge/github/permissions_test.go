package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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
	otherBefore := len(f.requests)
	c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "other"})(&a)
	if a.Write || len(f.requests) != otherBefore+1 || f.requests[otherBefore].URL.Path != "/repos/fixture/other/collaborators/fixture-owner/permission" {
		t.Fatal("other repository was not independently verified")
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

func TestPermissionRefusalStopsFurtherLookups(t *testing.T) {
	for _, tc := range []struct {
		status  int
		capture string
	}{
		{403, "rate-limited"}, {429, "rate-limited"},
		// Status-only invariant variants of a captured non-rate-limit refusal.
		{401, "not-found"}, {403, "not-found"},
	} {
		t.Run(http.StatusText(tc.status)+"/"+tc.capture, func(t *testing.T) {
			allowed := captureFile(t, "permission")
			limited := captureFile(t, tc.capture)
			limited.Status = tc.status
			limited.Request = "GET /repos/fixture/repository/collaborators/limited/permission"
			f := &fake{captures: map[string]capture{allowed.Request: allowed, limited.Request: limited}}
			c := newClient("marker", f)
			repo := forge.Repo{Owner: "fixture", Name: "repository"}
			resolve := c.authorResolver(context.Background(), repo)
			writer := forge.Author{Login: "fixture-owner"}
			resolve(&writer)
			if !writer.Write {
				t.Fatal("captured writer not verified")
			}
			a := forge.Author{Login: "limited"}
			resolve(&a)
			if a.Write {
				t.Fatal("limited author was promoted")
			}
			before := len(f.requests)
			for _, login := range []string{"limited", "another", "yet-another"} {
				a := forge.Author{Login: login, Write: true}
				resolve(&a)
				if a.Write {
					t.Fatal("unverified author was promoted after refusal")
				}
			}
			resolve(&writer)
			if !writer.Write || len(f.requests) != before {
				t.Fatal("refusal did not stop lookups or lost an already verified author")
			}
			// The hold belongs to this read, not to the client or a later read.
			c.authorResolver(context.Background(), repo)(&writer)
			if !writer.Write || len(f.requests) != before+1 {
				t.Fatal("later read did not verify again")
			}
		})
	}
}

func TestPermissionLookupsSkipFailedPages(t *testing.T) {
	// Explicit pagination-failure variants of captured list payloads.
	for _, kind := range []string{"issues", "pulls", "comments"} {
		t.Run(kind, func(t *testing.T) {
			f := newFake(t)
			source, path := "issues-page-2", "/repos/urfave/cli/issues"
			if kind == "pulls" {
				source, path = "pulls", "/repos/urfave/cli/pulls"
			}
			if kind == "comments" {
				source, path = "issue-comments", "/repos/cli/cli/issues/15104/comments"
			}
			cap := captureFile(t, source)
			q := page(1, 100)
			if kind != "comments" {
				q.Set("state", "all")
				q.Set("sort", "updated")
				q.Set("direction", "desc")
			}
			cap.Headers = map[string]string{"Link": `<https://api.github.com/next>; rel="next"`}
			f.captures["GET "+path+"?"+q.Encode()] = cap
			q.Set("page", "2")
			failure := captureFile(t, "rate-limited")
			f.captures["GET "+path+"?"+q.Encode()] = failure
			c := newClient("marker", f)
			var err error
			switch kind {
			case "issues":
				_, err = c.Issues(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, forge.All)
			case "pulls":
				_, err = c.Pulls(context.Background(), forge.Repo{Owner: "urfave", Name: "cli"}, forge.All)
			case "comments":
				_, err = c.comments(context.Background(), path, func(*forge.Author) { t.Error("failed comment page resolved an author") })
			}
			var refusal *forge.Error
			if !errors.As(err, &refusal) || !refusal.RateLimited {
				t.Fatalf("missing page failure: %v", err)
			}
			for _, r := range f.requests {
				if strings.Contains(r.URL.Path, "/collaborators/") {
					t.Errorf("failed page triggered permission lookup: %s", r.URL.Path)
				}
			}
		})
	}
}

// A transport failure after refusal headers must not discard the refusal status.
func TestPermissionInterruptedRefusalStopsFurtherLookups(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFake(t)
			f.override = func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(interruptedPermissionBody{}), Request: r}, nil
			}
			c := newClient("marker", f)
			resolve := c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "repository"})
			for _, login := range []string{"first", "second"} {
				a := forge.Author{Login: login, Write: true}
				resolve(&a)
				if a.Write {
					t.Fatal("interrupted refusal promoted author")
				}
			}
			if len(f.requests) != 1 {
				t.Fatalf("got %d requests after refusal", len(f.requests))
			}
		})
	}
}

type interruptedPermissionBody struct{}

func (interruptedPermissionBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// permissionEndpoint serves captures through the fake and answers every
// permission lookup with answer, counting the lookups.
type permissionEndpoint struct {
	inner   *fake
	answer  func(*http.Request) (*http.Response, error)
	lookups int
}

func (p *permissionEndpoint) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.Contains(r.URL.Path, "/collaborators/") {
		p.lookups++
		return p.answer(r)
	}
	return p.inner.RoundTrip(r)
}

// manyAuthors serves one page of 100 issues with distinct authors: variants of
// a captured issue that change only its number and author.
func manyAuthors(t *testing.T, answer func(*http.Request) (*http.Response, error)) (*permissionEndpoint, forge.Repo) {
	t.Helper()
	source := captureFile(t, "issues-page-2")
	var items []map[string]any
	if err := json.Unmarshal(source.Body, &items); err != nil {
		t.Fatal(err)
	}
	var item map[string]any
	for _, i := range items {
		if _, pr := i["pull_request"]; !pr {
			item = i
			break
		}
	}
	if item == nil {
		t.Fatal("capture has no issue")
	}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var list []json.RawMessage
	for n := 0; n < 100; n++ {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		v["number"] = 1000 + n
		v["user"].(map[string]any)["login"] = fmt.Sprintf("author-%d", n)
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, b)
	}
	body, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	q := page(1, 100)
	q.Set("state", "all")
	q.Set("sort", "updated")
	q.Set("direction", "desc")
	f := &fake{captures: map[string]capture{}}
	f.captures["GET /repos/urfave/cli/issues?"+q.Encode()] = capture{Status: 200, Body: body}
	return &permissionEndpoint{inner: f, answer: answer}, forge.Repo{Owner: "urfave", Name: "cli"}
}

func readManyAuthors(t *testing.T, ctx context.Context, c *client, repo forge.Repo) {
	t.Helper()
	out, err := c.Issues(ctx, repo, forge.All)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 100 {
		t.Fatalf("got %d issues", len(out.Items))
	}
	for _, i := range out.Items {
		if i.Author.Write {
			t.Fatalf("%s was promoted after a failed lookup", i.Author.Login)
		}
	}
}

func TestPermissionFailureStopsFurtherLookups(t *testing.T) {
	failed := captureFile(t, "not-found")
	for _, tc := range []struct {
		name   string
		answer func(*http.Request) (*http.Response, error)
	}{
		{"transport error", func(*http.Request) (*http.Response, error) { return nil, errors.New("connection reset by peer") }},
		{"timeout", func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }},
		// Status-only variants of a captured error answer.
		{"500", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(failed.Body)), Request: r}, nil
		}},
		{"503", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(failed.Body)), Request: r}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, repo := manyAuthors(t, tc.answer)
			c := newClient("marker", p)
			readManyAuthors(t, context.Background(), c, repo)
			if p.lookups != 1 {
				t.Fatalf("one read made %d permission lookups after a failure", p.lookups)
			}
			// The hold belongs to this read: a later read tries again.
			readManyAuthors(t, context.Background(), c, repo)
			if p.lookups != 2 {
				t.Fatalf("later read made %d more permission lookups, want 1", p.lookups-1)
			}
		})
	}
}

func TestPermissionLookupsShareTimeBound(t *testing.T) {
	t.Run("blocked endpoint", func(t *testing.T) {
		p, repo := manyAuthors(t, func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		c := newClient("marker", p)
		c.permissionBudget = 100 * time.Millisecond
		// The outer limit only keeps a regression from hanging the test.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		start := time.Now()
		readManyAuthors(t, ctx, c, repo)
		if elapsed := time.Since(start); elapsed > 5*time.Second || p.lookups != 1 {
			t.Fatalf("read took %s with %d lookups against a blocked endpoint", elapsed, p.lookups)
		}
	})
	// Answers that concern one author alone do not stop lookups, but slow ones
	// still share the read's bound.
	t.Run("slow not found", func(t *testing.T) {
		notFound := captureFile(t, "not-found")
		p, repo := manyAuthors(t, func(r *http.Request) (*http.Response, error) {
			select {
			case <-time.After(50 * time.Millisecond):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: notFound.Status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(notFound.Body)), Request: r}, nil
		})
		c := newClient("marker", p)
		c.permissionBudget = 300 * time.Millisecond
		start := time.Now()
		readManyAuthors(t, context.Background(), c, repo)
		if elapsed := time.Since(start); elapsed > 3*time.Second || p.lookups < 2 || p.lookups > 10 {
			t.Fatalf("read took %s with %d lookups against a slow endpoint", elapsed, p.lookups)
		}
	})
}

// Enterprise Managed Users have logins of the form handle_shortcode. The
// response is the captured admin projection with only the login replaced.
func TestPermissionManagedUserLogin(t *testing.T) {
	const login = "octocat_acme"
	cap := captureFile(t, "permission")
	cap.Request = "GET /repos/fixture/repository/collaborators/" + login + "/permission"
	cap.Body = []byte(strings.Replace(string(cap.Body), `"login":"fixture-owner"`, `"login":"`+login+`"`, 1))
	if !strings.Contains(string(cap.Body), login) {
		t.Fatal("capture no longer carries the login to replace")
	}
	f := &fake{captures: map[string]capture{cap.Request: cap}}
	c := newClient("marker", f)
	a := forge.Author{Login: login}
	c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "repository"})(&a)
	if !a.Write {
		t.Fatal("managed-user admin was not verified")
	}
	if len(f.requests) != 1 || f.requests[0].URL.Path != "/repos/fixture/repository/collaborators/"+login+"/permission" {
		t.Fatalf("unexpected permission requests: %v", f.requests)
	}
}

// A login that cannot be exactly one path segment is never sent.
func TestPermissionLoginOutsideOnePathSegmentIsNotSent(t *testing.T) {
	for _, login := range []string{
		"", ".", "..", "/", "?", "#", "%", " ", "_", "__",
		"a/b", "a.b", "a?b", "a#b", "a%2fb", "a b", "a\\b", "a\nb",
		"a_/b", "a_.b", "a_?b", "a_#b", "a_%2fb", "a_ b", "_a", "a_b/", "a_b[bot]/",
	} {
		f := newFake(t)
		c := newClient("marker", f)
		a := forge.Author{Login: login, Write: true}
		c.authorResolver(context.Background(), forge.Repo{Owner: "fixture", Name: "repository"})(&a)
		if a.Write || len(f.requests) != 0 {
			t.Errorf("login %q: Write=%v requests=%d", login, a.Write, len(f.requests))
		}
	}
}
