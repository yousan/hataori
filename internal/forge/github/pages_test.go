package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/forge"
)

// requested lists the page numbers of the requests sent to a path.
func requested(f *fake, path string) []string {
	var out []string
	for _, r := range f.requests {
		if r.URL.Path == path {
			out = append(out, r.URL.Query().Get("page"))
		}
	}
	return out
}

// A conversation longer than the adapter reads gives its newest comments:
// the captured first page names the last page, and the adapter reads the
// pages that end there instead of the second and third.
func TestLongListReadsNewestPages(t *testing.T) {
	f := newFake(t)
	c := newClient("marker", f)
	c.pageSize, c.pages = 5, 3
	d, err := c.Issue(context.Background(), forge.Repo{Owner: "golang", Name: "go"}, 51679)
	if err != nil {
		t.Fatal(err)
	}
	if got := requested(f, "/repos/golang/go/issues/51679/comments"); !slices.Equal(got, []string{"1", "76", "77"}) {
		t.Fatalf("pages read: %v", got)
	}
	const base = "https://github.com/golang/go/pull/51679#issuecomment-"
	want := []string{"1482062793", "1482085313", "1482128781", "1482132391", "1482139150", "1482143227", "1482235586", "1483051516", "1483064140"}
	if len(d.Comments.Items) != len(want) || !d.Comments.More {
		t.Fatalf("comments: %d more=%v", len(d.Comments.Items), d.Comments.More)
	}
	for i, id := range want {
		if got := d.Comments.Items[i].URL; got != base+id {
			t.Errorf("comment %d: %s", i, got)
		}
	}
	for _, x := range d.Comments.Items {
		if x.URL == base+"1067868900" {
			t.Fatal("the oldest comment was read")
		}
	}
	if newest := d.Comments.Items[len(d.Comments.Items)-1]; newest.Created.Format("2006-01-02T15:04:05Z") != "2023-03-24T16:13:33Z" || newest.Author.Login != "gopherbot" {
		t.Fatalf("newest comment: %+v", newest)
	}
}

// pagedList answers a list of n items, numbered from 1, page by page as
// GitHub does, with the Link header link builds for each page.
func pagedList(n, size int, link func(page, last int) string) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		last := (n + size - 1) / size
		var items []string
		for i := (p-1)*size + 1; i <= min(p*size, n); i++ {
			items = append(items, fmt.Sprintf(`{"body":"%d","state":"COMMENTED"}`, i))
		}
		if l := link(p, last); l != "" {
			h.Set("Link", l)
		}
		body := "[" + strings.Join(items, ",") + "]"
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
}

// githubLink builds a Link header in the form GitHub sends on a page list.
func githubLink(path string, size int) func(page, last int) string {
	return func(p, last int) string {
		u := func(n int) string {
			return fmt.Sprintf("<https://api.github.com/repositories/1%s?page=%d&per_page=%d>", path, n, size)
		}
		var parts []string
		if p > 1 {
			parts = append(parts, u(p-1)+`; rel="prev"`)
		}
		if p < last {
			parts = append(parts, u(p+1)+`; rel="next"`, u(last)+`; rel="last"`)
		}
		if p > 1 {
			parts = append(parts, u(1)+`; rel="first"`)
		}
		return strings.Join(parts, ", ")
	}
}

func bodies[T any](items []T, body func(T) string) []string {
	var out []string
	for _, x := range items {
		out = append(out, body(x))
	}
	return out
}

func numbers(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, strconv.Itoa(i))
	}
	return out
}

// Each list a pull request reads oldest first, the reviews, the conversation
// and the comments on changed lines, gives its newest items when it is longer
// than the adapter reads, within the same three requests.
func TestPullListsReadNewestPages(t *testing.T) {
	const size, n = 100, 734
	for _, path := range []string{"/repos/a/b/pulls/1/reviews", "/repos/a/b/issues/1/comments", "/repos/a/b/pulls/1/comments"} {
		t.Run(path, func(t *testing.T) {
			f := &fake{}
			long := pagedList(n, size, githubLink(path, size))
			short := pagedList(1, size, githubLink(path, size))
			f.override = func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/repos/a/b/pulls/1":
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"number":1,"head":{"sha":"` + checksCommit + `"}}`)), Request: r}, nil
				case path:
					return long(r)
				case "/repos/a/b/commits/" + checksCommit + "/status":
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"sha":"` + checksCommit + `"}`)), Request: r}, nil
				case "/repos/a/b/commits/" + checksCommit + "/check-runs":
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"check_runs":[]}`)), Request: r}, nil
				}
				if strings.Contains(r.URL.Path, "/collaborators/") {
					return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
				}
				return short(r)
			}
			c := newClient("marker", f)
			p, err := c.Pull(context.Background(), forge.Repo{Owner: "a", Name: "b"}, 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := requested(f, path); !slices.Equal(got, []string{"1", "7", "8"}) {
				t.Fatalf("pages read: %v", got)
			}
			var got []string
			var more bool
			switch path {
			case "/repos/a/b/pulls/1/reviews":
				got, more = bodies(p.Reviews.Items, func(x forge.Review) string { return x.Body }), p.Reviews.More
			case "/repos/a/b/issues/1/comments":
				got, more = bodies(p.Comments.Items, func(x forge.Comment) string { return x.Body }), p.Comments.More
			default:
				got, more = bodies(p.ReviewComments.Items, func(x forge.Comment) string { return x.Body }), p.ReviewComments.More
			}
			if !slices.Equal(got, numbers(601, n)) || !more {
				t.Fatalf("items %v..., %d, more=%v", got[:min(3, len(got))], len(got), more)
			}
		})
	}
}

// A list the adapter can read whole, or one whose last page it cannot tell,
// takes the same requests and gives the same items as before: the first
// pages in order.
func TestShortOrUnknownListsReadFirstPages(t *testing.T) {
	const size, path = 5, "/repos/a/b/issues/1/comments"
	cases := []struct {
		name  string
		n     int
		link  func(page, last int) string
		pages []string
		items []string
		more  bool
	}{
		{"exactly three pages", 15, githubLink(path, size), []string{"1", "2", "3"}, numbers(1, 15), false},
		{"two pages", 7, githubLink(path, size), []string{"1", "2"}, numbers(1, 7), false},
		{"one page", 3, githubLink(path, size), []string{"1"}, numbers(1, 3), false},
		{"no last page named", 40, func(p, last int) string {
			if p < last {
				return `<ignored>; rel="next"`
			}
			return ""
		}, []string{"1", "2", "3"}, numbers(1, 15), true},
		{"last page in another page size", 40, githubLink(path, 100), []string{"1", "2", "3"}, numbers(1, 15), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{override: pagedList(tc.n, size, tc.link)}
			c := newClient("marker", f)
			c.pageSize = size
			got, err := newestPages[comment](context.Background(), c, path, c.detailLimit)
			if err != nil {
				t.Fatal(err)
			}
			if pages := requested(f, path); !slices.Equal(pages, tc.pages) {
				t.Fatalf("pages read: %v", pages)
			}
			if items := bodies(got.Items, func(x comment) string { return x.Body }); !slices.Equal(items, tc.items) || got.More != tc.more {
				t.Fatalf("items %v more=%v", items, got.More)
			}
			old, err := pages[comment](context.Background(), c, path, c.detailLimit, nil, nil)
			if err != nil || !slices.Equal(bodies(old.Items, func(x comment) string { return x.Body }), tc.items) || old.More != tc.more {
				t.Fatalf("pages differs: %+v %v", old, err)
			}
		})
	}
}

// The adapter reads only the page number of the last page, and only when
// that address counts pages in the size it asked for.
func TestLastPage(t *testing.T) {
	captured := captureFile(t, "long-comments-page-1").Headers["link"]
	cases := []struct {
		header string
		size   int
		want   int
	}{
		{captured, 5, 77},
		{captured, 100, 0},
		{captureFile(t, "long-comments-page-77").Headers["link"], 5, 0},
		{captureFile(t, "issues-page-1").Headers["link"], 5, 0},
		{`<https://api.github.com/x?page=9&per_page=5>; rel="last"`, 5, 9},
		{`<https://api.github.com/x?page=9>; rel="last"`, 5, 0},
		{`<https://api.github.com/x?page=-2&per_page=5>; rel="last"`, 5, 0},
		{`<https://api.github.com/x?page=99999999999999999999&per_page=5>; rel="last"`, 5, 0},
		{`<https://api.github.com/x?page=9&per_page=5>; rel="next"`, 5, 0},
		{"", 5, 0},
	}
	for i, tc := range cases {
		if got := lastPage(tc.header, tc.size); got != tc.want {
			t.Errorf("case %d: lastPage = %d, want %d", i, got, tc.want)
		}
	}
}

// A last page at the largest int the parser accepts still takes at most
// the three requests of the bound, each for a page of 1 or more. The
// transport refuses every request past the tenth, so a loop that wraps
// around stops instead of running on.
func TestLargestLastPageKeepsTheRequestBound(t *testing.T) {
	const path = "/repos/a/b/issues/1/comments"
	var pagesAsked []string
	f := &fake{}
	f.override = func(r *http.Request) (*http.Response, error) {
		pagesAsked = append(pagesAsked, r.URL.Query().Get("page"))
		if len(pagesAsked) > 10 {
			return nil, errors.New("too many requests")
		}
		h := http.Header{}
		h.Set("Link", fmt.Sprintf(`<https://api.github.com/repositories/1%s?page=2&per_page=100>; rel="next", <https://api.github.com/repositories/1%s?page=%d&per_page=100>; rel="last"`, path, path, math.MaxInt))
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(`[{"body":"x"}]`)), Request: r}, nil
	}
	c := newClient("marker", f)
	got, err := newestPages[comment](context.Background(), c, path, c.detailLimit)
	if len(pagesAsked) > 3 {
		t.Fatalf("%d requests, pages %v", len(pagesAsked), pagesAsked)
	}
	for _, p := range pagesAsked {
		if n, e := strconv.Atoi(p); e != nil || n < 1 {
			t.Fatalf("page %q requested: %v", p, pagesAsked)
		}
	}
	want := []string{"1", strconv.Itoa(math.MaxInt - 1), strconv.Itoa(math.MaxInt)}
	if !slices.Equal(pagesAsked, want) || err != nil || len(got.Items) != 2 || !got.More {
		t.Fatalf("pages %v, %d items, more=%v, %v", pagesAsked, len(got.Items), got.More, err)
	}
}
