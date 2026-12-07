package runner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

// A failed read while rechecking a queued input is not a refusal: the input
// must stay queued, nothing may tell the thread that authority changed, and
// the next check must hand it over.
func TestPendingRevalidationReadFailureKeepsInput(t *testing.T) {
	for name, c := range map[string]struct {
		table, column string // renamed to make one revalidation query fail
		answer        bool
	}{
		"pending row": {table: "threads", column: "scope"},
		"thread":      {table: "sessions", column: "spec"},
		"answer turn": {table: "turns", column: "from_id", answer: true},
	} {
		t.Run(name, func(t *testing.T) {
			x := storedReader(t, fakeTerminalCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			co := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log,
				People:        people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}}),
				Subscriptions: &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return true }}}
			x.r.RevalidatePending = co.RevalidatePending
			data, request := `{"text":"the only copy"}`, ""
			if c.answer {
				request = "r1" // an answer from before Origin: its caller is read from its turn
			} else {
				b, err := json.Marshal(session.PendingInput{Input: control.Input{Text: "the only copy"}, Origin: &session.InputOrigin{Principal: "member", From: "chat:m", Text: "the only copy"}})
				if err != nil {
					t.Fatal(err)
				}
				data = string(b)
			}
			if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,request,data) VALUES(1,1,?,?)`, request, data); err != nil {
				t.Fatal(err)
			}
			rename := func(from, to string) {
				t.Helper()
				if _, err := x.r.Store.DB.Exec(`ALTER TABLE ` + c.table + ` RENAME COLUMN ` + from + ` TO ` + to); err != nil {
					t.Fatal(err)
				}
			}
			rename(c.column, c.column+"_unreadable")

			handed := 0
			give := func() (agent.Actions, error) { handed++; return agent.Actions{}, nil }
			err := x.r.handOver(x.lv, 1, c.answer, give)
			if !errors.Is(err, core.ErrPendingCheckFailed) || !errors.Is(err, core.ErrMachineUnchecked) || errors.Is(err, core.ErrForbidden) {
				t.Fatalf("read failure was not kept as an unchecked input: %v", err)
			}
			if handed != 0 {
				t.Fatal("unchecked input was handed over")
			}
			var rows, notices int
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=1`).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if rows != 1 {
				t.Fatal("a failed read deleted the queued input")
			}
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='machine_action' OR data LIKE '%authorization or scope changed%'`).Scan(&notices); err != nil {
				t.Fatal(err)
			}
			if notices != 0 {
				t.Fatalf("a failed read was reported as a refusal: %d events", notices)
			}
			if !x.lv.warmPending || !x.lv.pending {
				t.Fatal("the kept input was not scheduled for another check")
			}

			// The next poll rebuilds the codec and checks the row again.
			rename(c.column+"_unreadable", c.column)
			x.lv.warmPending = false
			if c.answer {
				// The read now succeeds and finds no caller turn: still unchecked,
				// never a refusal, so the answer stays queued.
				if err := x.r.handOver(x.lv, 1, true, give); !errors.Is(err, core.ErrMachineUnchecked) || errors.Is(err, core.ErrPendingCheckFailed) {
					t.Fatalf("legacy answer without a caller turn: %v", err)
				}
				return
			}
			if err := x.r.handOver(x.lv, 1, false, give); err != nil {
				t.Fatal(err)
			}
			if handed != 1 {
				t.Fatalf("the kept input was handed over %d times on the retry", handed)
			}
		})
	}
}
