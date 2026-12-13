package supervisor

import (
	"errors"
	"reflect"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// ReferenceRecord retains the plan's attribution and explicit omission state.
// Body contains only selected source bytes, with no headings or omission prose.
// Truncated distinguishes a bounded prefix from a complete (possibly empty)
// body. State, Withheld and OwnThread explain bodies omitted by the planner.
type ReferenceRecord struct {
	ReferenceEntry
	Body      string
	Truncated bool
}

// MaterializeMessageReferences selects text from the same normalized input
// snapshot that produced plan. Replanning binds the complete ordered selection
// to the supplied conversation/message identities, forward indices, attribution
// and omission facts before any body is returned. The caller must retain that
// snapshot: a plan carries no content version and cannot detect an edit that
// changes only text or reorders forwards without changing their count.
//
// Inputs must come from one driver/account, as for PlanMessageReferences. No
// source is fetched or recursively followed; files, previews and URLs are not
// read. This helper neither authorizes nor quotes/delivers text, applies trust
// policy, records accepted input nor changes marks. The parent's gates still
// apply before any record can be used in a prompt.
func MaterializeMessageReferences(plan []ReferenceEntry, in ReferenceInput) ([]ReferenceRecord, error) {
	expected, err := PlanMessageReferences(in)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(plan, expected) {
		return nil, errors.New("reference materialization: plan does not match source facts")
	}
	messages := make(map[surface.MessageRef]*surface.HistoryMessage, len(in.Recent)+2)
	messages[in.Trigger.Ref] = &in.Trigger
	for _, f := range in.Recent {
		messages[f.Ref] = f.Message
	}
	if in.Reply != nil {
		messages[in.Reply.Ref] = in.Reply.Message
	}
	var out []ReferenceRecord
	for _, entry := range plan {
		r := ReferenceRecord{ReferenceEntry: entry}
		if entry.State == ReferenceAvailable && !entry.Withheld && entry.OwnThread == 0 {
			// The matching plan proves the message and forward index exist.
			m := messages[entry.Ref]
			body := m.Text
			if entry.Source == ReferenceForward {
				body = m.Forwarded[entry.ForwardIndex].Text
			}
			if !utf8.ValidString(body) {
				return nil, errors.New("reference materialization: source text is not UTF-8")
			}
			n := len(body)
			if n > ReferenceTextBudget {
				n = ReferenceTextBudget
				for !utf8.RuneStart(body[n]) {
					n--
				}
			}
			r.Body, r.Truncated = body[:n], n < len(body)
		}
		out = append(out, r)
	}
	return out, nil
}
