package chat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The Japanese labels are spelled out here, not read from the catalog, so a
// changed or dropped mapping fails this test.
var decisionStateJapanese = map[string]string{
	"pending":               "保留中",
	"approved":              "承認済み",
	"denied":                "拒否済み",
	"revoked":               "取り消し済み",
	"superseded":            "置き換え済み",
	"authorization_changed": "権限変更あり",
}

// These are normalized operation results, not captured chat-service payloads.
func TestDashboardDecisionStateLabel(t *testing.T) {
	actions := []string{"request-review", "approve", "deny", "revoke"}
	states := []string{"pending", "approved", "denied", "revoked", "superseded", "authorization_changed",
		"", "unknown", "Approved", "approved ", "not_recorded", "承認済み", "{{.decision}}"}
	type decisionCase struct{ state, action, result string }
	var cases []decisionCase
	// Every state succeeds once, cycling through the actions; every action
	// is also refused, with a known state, both ways.
	for i, state := range states {
		cases = append(cases, decisionCase{state, actions[i%len(actions)], "success"})
	}
	for _, action := range actions {
		cases = append(cases, decisionCase{"approved", action, "stale"}, decisionCase{"approved", action, "forbidden"})
	}
	type outcome struct {
		callers  []control.Caller
		requests []control.DashboardSetupRequest
		links    int
	}
	for _, tc := range cases {
		state, action, result := tc.state, tc.action, tc.result
		var outcomes []outcome
		for _, recipient := range []struct {
			name, instance, owner, author, want string
		}{
			{"no-preference", "", "", owner, "en"},
			{"explicit-en", "", "en", owner, "en"},
			{"owner-en-over-instance-ja", "ja", "en", owner, "en"},
			{"owner-ja", "", "ja", owner, "ja"},
			{"instance-ja", "ja", "", owner, "ja"},
			// The deciding author is not the configured owner: the
			// owner's preference must not choose this author's DM.
			{"author-not-owner", "", "ja", hook, "en"},
		} {
			t.Run(fmt.Sprintf("%q/%s/%s/%s", state, action, result, recipient.name), func(t *testing.T) {
				status := control.DashboardSetupStatus{
					Reference: "ref-{{.decision}}-%s", Version: "v-{{.route}}",
					Requester: "申請者\"{{.decision}}", Identity: "other:識別\"approved",
					Scope: "scope\t\\\"approved", Route: "local-approved",
					State: state, Message: "Opaque backend: approved \"%s\"",
				}
				f := newFront(t, workspaces{})
				f.fe.Language = recipient.instance
				// Neither the channel's nor the requester's
				// preference may select the owner's DM language.
				f.fe.Scopes[channel] = Scope{Language: "ja"}
				f.fe.People = people.New([]people.Person{
					{Name: "owner", Language: recipient.owner, IDs: []string{"chat:" + owner}},
					{Name: status.Requester, Language: "ja", IDs: []string{status.Identity}},
				}, "owner", nil)
				a := &decisionLanguageAPI{status: status}
				switch result {
				case "stale":
					a.err = errors.New("stale private backend reason")
				case "forbidden":
					a.err = control.ErrForbidden
				}
				var callers []control.Caller
				f.fe.API = func(c control.Caller) control.API { callers = append(callers, c); return a }
				c := surface.Command{ID: "decision-state", Conv: chanConv, Author: fake.Person(recipient.author), Args: []surface.Arg{
					{Name: "action", Value: action}, {Name: "reference", Value: status.Reference},
					{Name: "version", Value: status.Version}, {Name: "scope", Value: status.Scope},
				}}
				if err := f.fe.dashboardDecision(context.Background(), c, action); err != nil {
					t.Fatal(err)
				}
				outcomes = append(outcomes, outcome{callers, a.requests, a.links})
				if a.links != 0 {
					t.Fatalf("label formatting requested %d sign-in links", a.links)
				}
				direct, err := f.driver.OpenDirect(context.Background(), recipient.author)
				if err != nil {
					t.Fatal(err)
				}
				posts := postsIn(f.driver, direct)
				want := decisionLanguageExpected(status, recipient.want, result != "success")
				if result == "success" {
					label := state
					if ja, ok := decisionStateJapanese[state]; ok && recipient.want == "ja" {
						label = ja
					}
					want = decisionStateExpected(status, recipient.want, label)
				}
				if len(posts) != 1 || posts[0] != want || len(postsIn(f.driver, chanConv)) != 0 {
					t.Fatalf("private reply=%q, want %q", posts, want)
				}
				if recipient.want == "en" && result == "success" {
					// English keeps the backend's raw state, byte for byte.
					if old := decisionLanguageExpected(status, "en", false); posts[0] != old {
						t.Fatalf("English reply changed: %q, want %q", posts[0], old)
					}
				}
			})
		}
		// Callers differ only by the author; the requests and the
		// links are the same whichever language the reply uses.
		for i, o := range outcomes {
			if !reflect.DeepEqual(o.requests, outcomes[0].requests) || len(o.requests) != 1 || o.links != 0 || len(o.callers) != 1 || o.callers[0].May != control.OpDashboardDecision {
				t.Fatalf("%q/%s/%s: outcome %d differs: %+v, first %+v", state, action, result, i, o, outcomes[0])
			}
		}
	}
}

func decisionStateExpected(s control.DashboardSetupStatus, language, label string) string {
	s.State = label
	return decisionLanguageExpected(s, language, false)
}
