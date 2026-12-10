package supervisor

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

// The answers here are normalized control.ForgeAnswer values, as the
// daemon hands them to the supervisor; no forge payload is parsed.

var budgetT0 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

func budgetAuthor(login string) control.ForgeAuthor {
	return control.ForgeAuthor{Login: login, Write: true}
}

func fixtureComment(n int, body string) control.ForgeComment {
	return control.ForgeComment{
		Author: budgetAuthor("worker"), Body: body, Created: budgetT0.Add(time.Duration(n) * time.Minute),
		URL: fmt.Sprintf("https://forge.example/c/%d", n),
	}
}

// budgetIssue is an issue with comments, the n-th created n minutes after
// budgetT0, each body naming itself as "comment-n".
func budgetIssue(body string, comments int, size int) control.ForgeAnswer {
	i := &control.ForgeIssueDetail{
		ForgeIssue: control.ForgeIssue{
			Number: 1729, Title: "Answers drop their newest comments", State: "open", Author: budgetAuthor("owner"),
			Labels: []string{"bug"}, Updated: budgetT0, URL: "https://forge.example/i/1729",
		},
		Body: body,
	}
	for n := range comments {
		i.Comments.Items = append(i.Comments.Items, fixtureComment(n, budgetText(fmt.Sprintf("comment-%d", n), size)))
	}
	return control.ForgeAnswer{Repo: "owner/repo", Issue: i}
}

// budgetPull is a pull request whose conversation comments are the even
// minutes and whose comments on changed lines are the odd ones.
func budgetPull(body string, reviews, comments, size int) control.ForgeAnswer {
	p := &control.ForgePullDetail{
		ForgePull: control.ForgePull{
			Number: 1730, Title: "Keep the newest comments", State: "open", Branch: "issue-1729", Base: "main",
			Author: budgetAuthor("owner"), Updated: budgetT0, URL: "https://forge.example/p/1730",
		},
		Body: body, Head: "0123456789abcdef0123456789abcdef01234567", MergeState: "clean",
		Files: control.ForgeFileList{Items: []control.ForgeFile{
			{Path: "internal/supervisor/forge_budget.go", Status: "added", Additions: 300},
			{Path: "b.go", Previous: "a.go", Status: "renamed", Additions: 1, Deletions: 1},
		}, More: true},
		Checks: control.ForgeChecks{Commit: "0123456789abcdef0123456789abcdef01234567", State: "success", Items: []control.ForgeCheck{
			{Kind: "check_run", Name: "test (ubuntu)", State: "completed", Conclusion: "success"},
			{Kind: "check_run", Name: "test (macos)", State: "completed", Conclusion: "success"},
		}},
	}
	for n := range reviews {
		p.Reviews.Items = append(p.Reviews.Items, control.ForgeReview{
			Author: budgetAuthor("reviewer"), State: "COMMENTED", Body: budgetText(fmt.Sprintf("review-%d", n), size),
			Submitted: budgetT0.Add(time.Duration(n) * time.Minute),
		})
	}
	for n := range comments {
		c := fixtureComment(n, budgetText(fmt.Sprintf("comment-%d", n), size))
		if n%2 == 0 {
			p.Comments.Items = append(p.Comments.Items, c)
		} else {
			c.Path = "internal/supervisor/forge_budget.go"
			p.ReviewComments.Items = append(p.ReviewComments.Items, c)
		}
	}
	p.Comments.More = true
	return control.ForgeAnswer{Repo: "owner/repo", Pull: p}
}

// budgetText is name, then multibyte filler up to about size bytes, then
// name again, so a test sees whether text is whole.
func budgetText(name string, size int) string {
	fill := strings.Repeat("あい", max(0, size-2*len(name))/6+1)
	return name + "\n" + fill + "\n" + name + "-end"
}

func checkBudgetText(t *testing.T, got string, limit int) {
	t.Helper()
	if len(got) > limit {
		t.Fatalf("answer has %d bytes, over the limit %d", len(got), limit)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("answer is not valid UTF-8")
	}
}

func omissionLines(text string) []string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "(Shortened to fit ") {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestForgeBudgetFitsUnchanged(t *testing.T) {
	for name, a := range map[string]control.ForgeAnswer{
		"issue":       budgetIssue("短い本文", 3, 2000),
		"pull":        budgetPull("短い本文", 2, 5, 1000),
		"no comments": budgetIssue(budgetText("issue-body", 3000), 0, 0),
	} {
		t.Run(name, func(t *testing.T) {
			r := control.ForgeRequest{Repo: "owner/repo"}
			want := forgeText(a, r)
			for _, limit := range []int{ForgeMax, len(want)} {
				if got := forgeBudgetText(a, r, limit); got != want {
					t.Errorf("limit %d: answer differs from forgeText\ngot:\n%s\nwant:\n%s", limit, got, want)
				}
			}
			if got := forgeBudgetText(a, r, len(want)-1); got == want || len(omissionLines(got)) != 1 {
				t.Errorf("one byte short: want a shortened answer with one omission line, got:\n%s", got)
			}
		})
	}
}

// The budget's parts, all shown, are forgeText's answer: the two do not
// drift apart.
func TestForgeBudgetPartsAreForgeText(t *testing.T) {
	withheldPull := budgetPull("body", 2, 4, 30)
	withheldPull.Pull.Withheld = true
	withheldPull.Pull.Body, withheldPull.Pull.Title, withheldPull.Pull.Branch = "", "", ""
	for i := range withheldPull.Pull.Files.Items {
		f := &withheldPull.Pull.Files.Items[i]
		f.Withheld, f.Path, f.Previous = true, "", ""
	}
	for i := range withheldPull.Pull.ReviewComments.Items {
		withheldPull.Pull.ReviewComments.Items[i].Path = ""
	}
	for name, a := range map[string]control.ForgeAnswer{
		"issue":         budgetIssue("本文\n\n二行目", 3, 40),
		"empty issue":   budgetIssue("", 0, 0),
		"pull":          budgetPull("本文", 3, 6, 40),
		"empty pull":    budgetPull("", 0, 0, 0),
		"withheld pull": withheldPull,
	} {
		t.Run(name, func(t *testing.T) {
			var d budgetDoc
			if a.Pull != nil {
				d = pullBudget(a)
			} else {
				d = issueBudget(a)
			}
			if got, want := d.whole(), forgeText(a, control.ForgeRequest{}); got != want {
				t.Errorf("parts differ from forgeText\ngot:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestForgeBudgetKeepsNewestComments(t *testing.T) {
	huge := budgetText("pull-body", 40000)
	a := budgetPull(huge, 6, 30, 1500)
	a.Pull.Reviews.Items[2].Body = budgetText("huge-review", 30000)
	r := control.ForgeRequest{Repo: "owner/repo"}
	if len(forgeText(a, r)) <= ForgeMax {
		t.Fatal("the answer fits; the test needs one that does not")
	}
	got := forgeBudgetText(a, r, ForgeMax)
	checkBudgetText(t, got, ForgeMax)

	for _, want := range []string{
		"Pull request #1730 of owner/repo\n", `"Keep the newest comments"`, "#1730 open", a.Pull.Head,
		"Body:\n", "Reviews: 6\n", "Comments: 15\n", "Comments on changed lines: 15\n", "Changed files: 2\n",
		"Checks of the head:\n", "(The forge has more comments than were read.)", "(The forge has more changed files than were read.)",
		bodyNote,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("answer lacks %q", want)
		}
	}

	// The comments kept are the newest, of both lists, and whole.
	kept := 0
	for n := 29; n >= 0; n-- {
		if !strings.Contains(got, fmt.Sprintf("comment-%d\n", n)) {
			break
		}
		if !strings.Contains(got, fmt.Sprintf("comment-%d-end", n)) {
			t.Errorf("comment-%d is not whole", n)
		}
		kept++
	}
	if kept < 2 {
		t.Fatalf("kept %d comments; want the newest of both lists:\n%s", kept, got)
	}
	if !strings.Contains(got, "review-5-end") || strings.Contains(got, "review-0\n") {
		t.Errorf("the reviews do not keep the newest and leave out the oldest")
	}
	for n := range 30 - kept {
		if strings.Contains(got, fmt.Sprintf("comment-%d\n", n)) {
			t.Errorf("older comment-%d is kept while a newer one is left out", n)
		}
	}
	lines := omissionLines(got)
	want := fmt.Sprintf("(Shortened to fit %d bytes: %d older comments of the 30 read are left out.)", ForgeMax, 30-kept)
	if len(lines) != 1 || lines[0] != want {
		t.Errorf("omission lines = %q, want [%q]", lines, want)
	}
	// Neither the body nor the reviews take more than a share: most of
	// the room is the comments'.
	if kept < 5 {
		t.Errorf("kept %d comments of 1.5 KB in %d bytes; the body and reviews crowd them out", kept, ForgeMax)
	}
	if strings.Contains(got, "huge-review-end") || strings.Contains(got, "pull-body-end") {
		t.Errorf("an oversized body or review is whole")
	}
}

// A pull request whose reviews do not all fit keeps the newest ones, the
// newest whole, and says how many of the oldest are left out.
func TestForgeBudgetKeepsNewestReviews(t *testing.T) {
	r := control.ForgeRequest{Repo: "owner/repo"}
	for _, body := range []string{"", budgetText("pull-body", 30000)} {
		t.Run(fmt.Sprintf("body %d bytes", len(body)), func(t *testing.T) {
			a := budgetPull(body, 30, 2, 800)
			if len(forgeText(a, r)) <= ForgeMax {
				t.Fatal("the answer fits; the test needs one that does not")
			}
			got := forgeBudgetText(a, r, ForgeMax)
			checkBudgetText(t, got, ForgeMax)
			if !strings.Contains(got, "comment-1\n") || !strings.Contains(got, "comment-1-end") {
				t.Errorf("the newest comment is not whole:\n%s", got)
			}
			kept := 0
			for n := 29; n >= 0 && strings.Contains(got, fmt.Sprintf("review-%d\n", n)); n-- {
				if !strings.Contains(got, fmt.Sprintf("review-%d-end", n)) {
					t.Errorf("review-%d is not whole", n)
				}
				kept++
			}
			if kept == 0 {
				t.Fatalf("the newest review is left out:\n%s", got)
			}
			if kept == 30 {
				t.Fatal("no review is left out; the test needs some to be")
			}
			for n := range 30 - kept {
				if strings.Contains(got, fmt.Sprintf("review-%d\n", n)) {
					t.Errorf("older review-%d is kept while a newer one is left out", n)
				}
			}
			if note := fmt.Sprintf(reviewsNote, 30-kept); strings.Count(got, note) != 1 {
				t.Errorf("answer lacks %q once", note)
			}
			if strings.Contains(got, listNote) {
				t.Errorf("the reviews are cut to their beginning")
			}
		})
	}
}

// The newest review is the one submitted last, wherever the forge lists
// it; too long to fit, its beginning is kept.
func TestForgeBudgetNewestReviewBySubmitted(t *testing.T) {
	r := control.ForgeRequest{}
	a := budgetPull(budgetText("pull-body", 30000), 30, 2, 800)
	a.Pull.Reviews.Items[3].Submitted = budgetT0.Add(time.Hour)
	a.Pull.Reviews.Items[3].State = "APPROVED"
	got := forgeBudgetText(a, r, ForgeMax)
	checkBudgetText(t, got, ForgeMax)
	if !strings.Contains(got, "- APPROVED by") || !strings.Contains(got, "review-3-end") {
		t.Errorf("the review submitted last is not whole:\n%s", got)
	}
	if strings.Contains(got, "review-0\n") {
		t.Errorf("the oldest review is kept")
	}

	a.Pull.Reviews.Items[3].Body = "最新の判定\n" + strings.Repeat("日本語の指摘🙂", 3000)
	for _, limit := range []int{ForgeMax, ForgeMax - 1, ForgeMax - 2, ForgeMax - 3} {
		got := forgeBudgetText(a, r, limit)
		checkBudgetText(t, got, limit)
		if !strings.Contains(got, "    最新の判定\n") || !strings.Contains(got, reviewNote) {
			t.Errorf("limit %d: the oversized newest review's beginning is missing:\n%s", limit, got)
		}
		if note := fmt.Sprintf(reviewsNote, 29); !strings.Contains(got, note) {
			t.Errorf("limit %d: answer lacks %q", limit, note)
		}
	}
}

func TestForgeBudgetNewestCommentWhole(t *testing.T) {
	r := control.ForgeRequest{}
	for _, tc := range []struct {
		name string
		a    func(size int) control.ForgeAnswer
	}{
		{"issue", func(size int) control.ForgeAnswer {
			a := budgetIssue(budgetText("issue-body", 20000), 5, 3000)
			a.Issue.Comments.Items[4].Body = budgetText("newest", size)
			return a
		}},
		{"pull, on a changed line", func(size int) control.ForgeAnswer {
			a := budgetPull(budgetText("pull-body", 20000), 3, 6, 3000)
			a.Pull.Reviews.Items[0].Body = budgetText("review", 20000)
			a.Pull.ReviewComments.Items[2].Body = budgetText("newest", size)
			return a
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The newest comment is whole whenever it fits beside the
			// identifying lines, the omission line and its list's heading,
			// all else left out; and the answer reaches up to such sizes.
			whole := 0
			for size := 15000; size < ForgeMax; size += 6 {
				a := tc.a(size)
				got := forgeBudgetText(a, r, ForgeMax)
				checkBudgetText(t, got, ForgeMax)
				if strings.Contains(got, "newest-end") {
					whole = size
					continue
				}
				if need := minimalNewest(a); need <= ForgeMax {
					t.Fatalf("size %d: the newest comment is cut, though %d bytes would hold it whole", size, need)
				}
			}
			if whole < ForgeMax-800 {
				t.Errorf("the newest comment is whole only up to about %d bytes", whole)
			}
		})
	}
}

// minimalNewest is the size of a's answer with only its identifying lines,
// the omission line, its newest comment whole under its list's heading, and
// the lines that say the forge had more comments.
func minimalNewest(a control.ForgeAnswer) int {
	var d budgetDoc
	if a.Pull != nil {
		d = pullBudget(a)
	} else {
		d = issueBudget(a)
	}
	c := d.comments[d.newest()[0]]
	s := d.sections[c.list]
	var others []string
	more := 0
	for i, x := range d.sections {
		if i != c.list {
			others = append(others, x.name)
		}
		if x.list >= 0 {
			more += len(x.tail) // the forge had more: said of every list
		}
	}
	return len(d.head) + len(omission(ForgeMax, len(d.comments)-1, len(d.comments), others)) + len(s.head) + len(c.text) + more
}

func TestForgeBudgetOversizedNewestComment(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		more     []string // the lines that say the forge had more comments
		a        control.ForgeAnswer
	}{
		{"issue", "Issue #1729 of owner/repo\n", nil, func() control.ForgeAnswer {
			a := budgetIssue(budgetText("issue-body", 30000), 4, 500)
			a.Issue.Comments.Items[3].Body = budgetText("newest", 50000)
			return a
		}()},
		{"pull", "Head: " + strings.Repeat("0123456789abcdef", 2) + "01234567;", []string{
			"(The forge has more comments than were read.)\n",
			"(The forge has more comments on changed lines than were read.)\n",
		}, func() control.ForgeAnswer {
			a := budgetPull(budgetText("pull-body", 30000), 4, 4, 500)
			a.Pull.Comments.Items[1].Body = budgetText("newest", 50000) // the 2nd conversation comment is minute 2
			a.Pull.ReviewComments.Items[1].Created = budgetT0           // minute 3 becomes the oldest
			a.Pull.ReviewComments.More = true
			return a
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, limit := range []int{ForgeMax, ForgeMax - 1, ForgeMax - 2, 4001, 4002, 4003} {
				got := forgeBudgetText(tc.a, control.ForgeRequest{}, limit)
				checkBudgetText(t, got, limit)
				if !strings.Contains(got, "    newest\n    あい") || !strings.Contains(got, commentNote) {
					t.Errorf("limit %d: the newest comment's beginning is missing:\n%s", limit, got)
				}
				if strings.Contains(got, "newest-end") {
					t.Errorf("limit %d: the oversized comment is whole", limit)
				}
				if len(omissionLines(got)) != 1 {
					t.Errorf("limit %d: want one omission line", limit)
				}
				if !strings.Contains(got, tc.id) {
					t.Errorf("limit %d: identifying lines missing", limit)
				}
				for _, m := range tc.more {
					if strings.Count(got, m) != 1 {
						t.Errorf("limit %d: want %q once", limit, m)
					}
				}
			}
		})
	}
}

func TestForgeBudgetNoComments(t *testing.T) {
	a := budgetIssue(budgetText("日本語の本文", 40000), 0, 0)
	got := forgeBudgetText(a, control.ForgeRequest{}, ForgeMax)
	checkBudgetText(t, got, ForgeMax)
	if !strings.Contains(got, "Issue #1729 of owner/repo\n") || !strings.Contains(got, "Comments: 0\n") {
		t.Errorf("identifying lines or comment heading missing:\n%s", got)
	}
	if lines := omissionLines(got); len(lines) != 1 || !strings.Contains(lines[0], ": 0 older comments of the 0 read") {
		t.Errorf("omission lines = %q", lines)
	}
	if !strings.Contains(got, bodyNote) || len(got) < ForgeMax-200 {
		t.Errorf("the body should fill the answer, cut: %d bytes", len(got))
	}
}

// Every limit across a run of multibyte text keeps to the limit, in valid
// UTF-8, with the newest comment's beginning.
func TestForgeBudgetMultibyteBoundaries(t *testing.T) {
	a := budgetPull(strings.Repeat("本文の一行。\n", 2000), 3, 9, 2000)
	a.Pull.Comments.Items[4].Body = "最新\n" + strings.Repeat("日本語のコメント🙂", 3000)
	for limit := 3000; limit < 3100; limit++ {
		got := forgeBudgetText(a, control.ForgeRequest{}, limit)
		checkBudgetText(t, got, limit)
		if !strings.Contains(got, "    最新\n") {
			t.Fatalf("limit %d: newest comment missing", limit)
		}
	}
	for limit := ForgeMax - 40; limit <= ForgeMax; limit++ {
		checkBudgetText(t, forgeBudgetText(a, control.ForgeRequest{}, limit), limit)
	}
}

func TestForgeBudgetTies(t *testing.T) {
	a := budgetPull(budgetText("pull-body", 30000), 0, 6, 4000)
	for i := range a.Pull.Comments.Items {
		a.Pull.Comments.Items[i].Created = budgetT0
	}
	for i := range a.Pull.ReviewComments.Items {
		a.Pull.ReviewComments.Items[i].Created = budgetT0
	}
	got := forgeBudgetText(a, control.ForgeRequest{}, ForgeMax)
	for range 5 {
		if again := forgeBudgetText(a, control.ForgeRequest{}, ForgeMax); again != got {
			t.Fatal("the answer differs between runs")
		}
	}
	// Ties go to the later list, then to the later place in it: the last
	// comment on a changed line is the newest.
	if !strings.Contains(got, "comment-5-end") {
		t.Errorf("the last comment on a changed line is not whole:\n%s", got)
	}
	if strings.Contains(got, "comment-0\n") {
		t.Errorf("the first conversation comment is kept")
	}
}

func TestForgeBudgetKeepsWithheld(t *testing.T) {
	const marker = "SECRET-MARKER"
	issue := budgetIssue(marker+" body", 10, 3000)
	issue.Issue.Withheld = true
	issue.Issue.Title = marker
	newest := &issue.Issue.Comments.Items[9]
	newest.Withheld, newest.Author.Write = true, false
	newest.Body = marker + " newest"
	issue.Issue.Comments.Items[8].Withheld = true
	issue.Issue.Comments.Items[8].Body = marker + " older"

	pull := budgetPull(budgetText("pull-body", 30000), 2, 6, 3000)
	pull.Pull.Withheld = true
	pull.Pull.Title, pull.Pull.Branch, pull.Pull.Body = marker, marker, marker
	pull.Pull.Reviews.Items[1].Withheld, pull.Pull.Reviews.Items[1].Body = true, marker
	for i := range pull.Pull.Files.Items {
		f := &pull.Pull.Files.Items[i]
		f.Withheld, f.Path, f.Previous = true, marker, marker
	}
	for i := range pull.Pull.ReviewComments.Items {
		pull.Pull.ReviewComments.Items[i].Path = marker
	}
	pull.Pull.ReviewComments.Items[2].Withheld = true // minute 5, the newest
	pull.Pull.ReviewComments.Items[2].Body = marker
	pull.Pull.Checks.Items[0].Withheld, pull.Pull.Checks.Items[0].Name = true, marker

	for name, a := range map[string]control.ForgeAnswer{"issue": issue, "pull": pull} {
		t.Run(name, func(t *testing.T) {
			if len(forgeText(a, control.ForgeRequest{})) <= ForgeMax {
				t.Fatal("the answer fits; the test needs one that does not")
			}
			got := forgeBudgetText(a, control.ForgeRequest{}, ForgeMax)
			checkBudgetText(t, got, ForgeMax)
			if strings.Contains(got, marker) {
				t.Errorf("withheld text is in the answer:\n%s", got)
			}
			if !strings.Contains(got, "(Its text is withheld") {
				t.Errorf("the newest, withheld comment is not shown as withheld:\n%s", got)
			}
		})
	}
}

func TestForgeBudgetLeavesInputUnchanged(t *testing.T) {
	a := budgetPull(budgetText("pull-body", 30000), 3, 12, 2000)
	a.Pull.Comments.Items[0].Created = budgetT0.Add(time.Hour) // out of order
	b := budgetPull(budgetText("pull-body", 30000), 3, 12, 2000)
	b.Pull.Comments.Items[0].Created = budgetT0.Add(time.Hour)
	forgeBudgetText(a, control.ForgeRequest{}, ForgeMax)
	if !reflect.DeepEqual(a, b) {
		t.Error("formatting changed the answer")
	}
	i := budgetIssue(budgetText("issue-body", 30000), 12, 2000)
	j := budgetIssue(budgetText("issue-body", 30000), 12, 2000)
	forgeBudgetText(i, control.ForgeRequest{}, ForgeMax)
	if !reflect.DeepEqual(i, j) {
		t.Error("formatting changed the answer")
	}
}

func TestForgeBudgetOtherReadsAreCut(t *testing.T) {
	a := control.ForgeAnswer{Repo: "owner/repo", Issues: &control.ForgeIssueList{}}
	for n := range 400 {
		a.Issues.Items = append(a.Issues.Items, control.ForgeIssue{Number: n, Title: "課題の題名", State: "open", Author: budgetAuthor("owner")})
	}
	r := control.ForgeRequest{Repo: "owner/repo", Read: control.ForgeReadIssues}
	if got, want := forgeBudgetText(a, r, ForgeMax), cut(forgeText(a, r), ForgeMax); got != want {
		t.Error("a list is not cut as before")
	}
}
