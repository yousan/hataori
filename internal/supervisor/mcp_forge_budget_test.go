package supervisor

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// forgeAPI answers every forge read with answer and records the request.
type forgeAPI struct {
	control.API
	answer control.ForgeAnswer
	got    control.ForgeRequest
}

func (f *forgeAPI) Forge(_ context.Context, r control.ForgeRequest) (control.ForgeAnswer, error) {
	f.got = r
	return f.answer, nil
}

// read_pull and read_issue answer a long pull request or issue with its
// newest comments, leaving out the oldest, in at most ForgeMax bytes.
func TestForgeToolKeepsNewestComments(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		answer control.ForgeAnswer
	}{
		{ToolPull, budgetPull(budgetText("pull-body", 3000), 2, 40, 1500)},
		{ToolIssue, budgetIssue(budgetText("issue-body", 3000), 40, 1500)},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			api := &forgeAPI{answer: tc.answer}
			m := &MCP{Dial: func() (control.API, error) { return api, nil }, Scope: "C0123"}
			got, isErr := call(t, m, tc.tool, `{"repo":"owner/repo","number":1730}`)
			if isErr {
				t.Fatalf("%s failed: %s", tc.tool, got)
			}
			if len(forgeText(tc.answer, api.got)) <= ForgeMax {
				t.Fatal("the answer fits; the test needs one that does not")
			}
			checkBudgetText(t, got, ForgeMax)

			if !strings.Contains(got, "comment-39\n") || !strings.Contains(got, "comment-39-end") {
				t.Fatalf("the newest comment is not whole in the answer:\n%s", got)
			}
			kept := 0
			for n := 39; n >= 0 && strings.Contains(got, fmt.Sprintf("comment-%d\n", n)); n-- {
				kept++
			}
			for n := range 40 - kept {
				if strings.Contains(got, fmt.Sprintf("comment-%d\n", n)) {
					t.Errorf("older comment-%d is kept while a newer one is left out", n)
				}
			}
			if kept == 40 {
				t.Fatal("no comment is left out; the test needs some to be")
			}
			lines := omissionLines(got)
			want := fmt.Sprintf("(Shortened to fit %d bytes: %d older comments of the 40 read are left out.)", ForgeMax, 40-kept)
			if len(lines) != 1 || lines[0] != want {
				t.Errorf("omission lines = %q, want [%q]", lines, want)
			}
		})
	}
}

// An answer that fits is the tool's answer unchanged.
func TestForgeToolFitsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		answer control.ForgeAnswer
	}{
		{ToolPull, budgetPull("A short body.", 1, 3, 100)},
		{ToolIssue, budgetIssue("A short body.", 3, 100)},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			api := &forgeAPI{answer: tc.answer}
			m := &MCP{Dial: func() (control.API, error) { return api, nil }, Scope: "C0123"}
			got, isErr := call(t, m, tc.tool, `{"repo":"owner/repo","number":1730}`)
			if isErr {
				t.Fatalf("%s failed: %s", tc.tool, got)
			}
			if want := forgeText(tc.answer, api.got); got != want {
				t.Errorf("answer changed:\n got %q\nwant %q", got, want)
			}
		})
	}
}
