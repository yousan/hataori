package runner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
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
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='machine_action' OR CAST(data AS TEXT) LIKE '%authorization or scope changed%'`).Scan(&notices); err != nil {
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

// awayPendingReader is a remote thread with queued inputs whose stored caller
// Away reconstructs: an ordinary-only member who may send in scope s.
func awayPendingReader(t *testing.T, ids ...int64) (*reader, *control.Caller) {
	t.Helper()
	x := storedReader(t, &subscriptionHeldCodec{})
	x.r.Machine = &session.Machine{Store: x.r.Store}
	fresh := &control.Caller{Principal: "member", From: "chat:m", Scopes: []string{"s"}, May: control.OpSend, OrdinaryOnly: true}
	co := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log,
		People: people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}}),
		Scopes: map[string]core.Scope{"s": {Enabled: true}},
		Away: &core.MachineAway{Caller: func(context.Context, control.Caller, string, string) (control.Caller, error) {
			return *fresh, nil
		}}}
	x.r.RevalidatePending = co.RevalidatePending
	// The fixture's thread was placed locally; place it on a remote machine.
	for _, q := range []string{
		`INSERT INTO machines(key) VALUES('remote')`,
		`DROP TRIGGER threads_machine_fixed`,
		`UPDATE threads SET machine='remote' WHERE id=1`,
	} {
		if _, err := x.r.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	authority, err := json.Marshal(struct {
		Caller    control.Caller
		Operation control.Ops
	}{control.Caller{Principal: "member", From: "chat:m"}, control.OpSend})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		data, _ := json.Marshal(session.PendingInput{Input: control.Input{Text: "queued"}, Origin: &session.InputOrigin{Principal: "member", From: "chat:m", Text: "queued"}})
		if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,authority) VALUES(?,1,?,?)`, id, string(data), string(authority)); err != nil {
			t.Fatal(err)
		}
	}
	return x, fresh
}

func pendingRows(t *testing.T, x *reader) int {
	t.Helper()
	var n int
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func withdrawnNotices(t *testing.T, x *reader) int {
	t.Helper()
	var n int
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='machine_action' AND CAST(data AS TEXT) LIKE '%authorization or scope changed%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A failed read of the thread's kind, after Away rebuilt the caller, decides
// nothing: the inputs stay queued and later reach the agent once each, in order.
func TestAwayPendingThreadReadFailureKeepsInputs(t *testing.T) {
	x, _ := awayPendingReader(t, 1, 2)
	codec := x.lv.codec.(*subscriptionHeldCodec)
	if _, err := x.r.Store.DB.Exec(`ALTER TABLE threads RENAME COLUMN kind TO kind_unreadable`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		err := x.r.handOver(x.lv, id, false, func() (agent.Actions, error) {
			return x.r.codecInput(x.lv, agent.Input{ID: strconv.FormatInt(id, 10), Text: "queued"})
		})
		if !errors.Is(err, core.ErrPendingCheckFailed) || errors.Is(err, core.ErrForbidden) {
			t.Fatalf("input %d: a failed kind read was not kept unchecked: %v", id, err)
		}
	}
	if pendingRows(t, x) != 2 || withdrawnNotices(t, x) != 0 || len(codec.inputs) != 0 {
		t.Fatalf("failed read withdrew or delivered: rows=%d notices=%d delivered=%v", pendingRows(t, x), withdrawnNotices(t, x), codec.inputs)
	}
	if !x.lv.warmPending || !x.lv.pending {
		t.Fatal("kept inputs were not scheduled for another check")
	}

	if _, err := x.r.Store.DB.Exec(`ALTER TABLE threads RENAME COLUMN kind_unreadable TO kind`); err != nil {
		t.Fatal(err)
	}
	// The next poll: recovery hands the durable rows over in order.
	x.lv.warmPending, x.lv.handed = false, nil
	x.r.handOverPending(x.lv)
	x.r.handOverPending(x.lv)
	if !reflect.DeepEqual(codec.inputs, []string{"1", "2"}) {
		t.Fatalf("recovery delivered %v, want [1 2] once each", codec.inputs)
	}
	if withdrawnNotices(t, x) != 0 {
		t.Fatal("recovery reported a refusal")
	}
}

// Decided refusals on the same path still withdraw the input.
func TestAwayPendingDecidedRefusalStillWithdraws(t *testing.T) {
	for name, change := range map[string]func(*reader, *control.Caller){
		"grant revoked": func(_ *reader, c *control.Caller) { c.May = control.OpRead },
		"scope hidden":  func(_ *reader, c *control.Caller) { c.Scopes = []string{"other"} },
		"confined target": func(x *reader, _ *control.Caller) {
			// The store keeps confined threads local; the check is defence in depth.
			if _, err := x.r.Store.DB.Exec(`DROP TRIGGER threads_machine_confined_update; UPDATE threads SET kind='supervisor' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x, fresh := awayPendingReader(t, 1)
			change(x, fresh)
			handed := 0
			err := x.r.handOver(x.lv, 1, false, func() (agent.Actions, error) { handed++; return agent.Actions{}, nil })
			if err == nil || errors.Is(err, core.ErrMachineUnchecked) {
				t.Fatalf("decided refusal was kept as unchecked: %v", err)
			}
			if pendingRows(t, x) != 0 || withdrawnNotices(t, x) != 1 || handed != 0 {
				t.Fatalf("refusal: rows=%d notices=%d handed=%d", pendingRows(t, x), withdrawnNotices(t, x), handed)
			}
		})
	}
}
