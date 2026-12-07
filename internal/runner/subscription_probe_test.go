package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func subscriptionProbeReader(t *testing.T) (*reader, *core.Core) {
	t.Helper()
	x := storedReader(t, fakeTerminalCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	c := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log,
		People: people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}})}
	raw, err := json.Marshal(firstInput{Principal: "member", From: "chat:m", Text: "preserve initial payload", Key: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='creating',first_input=? WHERE id=1`, string(raw)); err != nil {
		t.Fatal(err)
	}
	x.r.PrepareInitial = c.PrepareInitial
	x.r.RevalidateInitial = c.RevalidateInitial
	return x, c
}

func TestSubscriptionInitialProbeOutsideTransaction(t *testing.T) {
	for _, boundary := range []string{"handoff", "write"} {
		for _, shared := range []bool{true, false} {
			name := boundary + map[bool]string{true: "/shared", false: "/unknown"}[shared]
			t.Run(name, func(t *testing.T) {
				x, c := subscriptionProbeReader(t)
				probes := 0
				c.Subscriptions = &core.Subscriptions{Probe: func(ctx context.Context, account core.LoginAccount) bool {
					probes++
					// This is the same single connection used by unrelated commits and
					// remote health work. The probe must never hold it in a transaction.
					probeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
					defer cancel()
					var n int
					if err := x.r.Store.DB.QueryRowContext(probeCtx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil {
						t.Errorf("login probe held store transaction: %v", err)
						return false
					}
					return shared
				}}
				if boundary == "handoff" {
					x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
					b := x.r.read(x.lv)
					if b.err != nil {
						t.Fatal(b.err)
					}
					first, err := x.r.commit(x.lv, b)
					if err != nil {
						t.Fatal(err)
					}
					if (first != nil) != shared {
						t.Errorf("first=%+v, shared=%v", first, shared)
					}
					var offset int64
					if err := x.r.Store.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=1`).Scan(&offset); err != nil {
						t.Fatal(err)
					}
					if offset != b.offset || offset == 0 {
						t.Fatalf("unrelated read batch did not commit: offset=%d want=%d", offset, b.offset)
					}
				} else {
					err := x.r.revalidateActions(x.lv, agent.Actions{Inputs: []string{firstInputID}, Write: [][]byte{[]byte("input")}})
					if shared && err != nil || !shared && !errors.Is(err, core.ErrForbidden) {
						t.Errorf("write revalidation shared=%v: %v", shared, err)
					}
				}
				if probes != 1 {
					t.Errorf("probes=%d, want 1", probes)
				}
				var raw string
				if err := x.r.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=1`).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				if shared {
					if !strings.Contains(raw, "preserve initial payload") {
						t.Fatal("shared billing lost initial payload")
					}
				} else {
					var archived string
					if err := x.r.Store.DB.QueryRow(`SELECT data FROM machine_rejected_inputs WHERE session_id=1`).Scan(&archived); err != nil {
						t.Fatal(err)
					}
					if raw != "" || !strings.Contains(archived, "preserve initial payload") {
						t.Fatalf("refusal lost payload: initial=%q archive=%q", raw, archived)
					}
				}
			})
		}
	}
}

func TestSubscriptionMissingInitialEvidenceCommitsReadAndKeepsRetry(t *testing.T) {
	for _, sent := range []bool{false, true} {
		for _, mismatch := range []bool{false, true} {
			name := fmt.Sprintf("sent=%v/mismatch=%v", sent, mismatch)
			t.Run(name, func(t *testing.T) {
				x, c := subscriptionProbeReader(t)
				c.Subscriptions = &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return true }}
				if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='idle' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
				if sent {
					if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Send, Principal: "member", From: "chat:m", Text: "preserve initial payload"}); err != nil {
						t.Fatal(err)
					}
					raw, _ := json.Marshal(firstInput{Principal: "member", From: "chat:m", Text: "preserve initial payload", Key: "initial", Sent: true})
					if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=1`, string(raw)); err != nil {
						t.Fatal(err)
					}
					x.lv.resend = true
				}
				wantText := "preserve initial payload"
				x.r.PrepareInitial = func(ctx context.Context, sid int64) context.Context {
					if !mismatch {
						return ctx
					} // no observation, not a negative login observation
					prepared := c.PrepareInitial(ctx, sid)
					wantText = "replacement payload"
					if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=replace(first_input,'preserve initial payload','replacement payload') WHERE id=?`, sid); err != nil {
						t.Fatal(err)
					}
					return prepared
				}
				x.hooks(hookLine("unrelated", `{"t":"nothing"}`))
				b := x.r.read(x.lv)
				if b.err != nil {
					t.Fatal(b.err)
				}
				first, err := x.r.commit(x.lv, b)
				if err != nil || first != nil {
					t.Fatalf("missing evidence aborted read or authorized delivery: first=%+v err=%v", first, err)
				}
				var offset int64
				var raw string
				if err := x.r.Store.DB.QueryRow(`SELECT log_offset,first_input FROM sessions WHERE id=1`).Scan(&offset, &raw); err != nil {
					t.Fatal(err)
				}
				if offset != b.offset || offset == 0 || !strings.Contains(raw, wantText) {
					t.Fatalf("read/input not retained: offset=%d want=%d input=%q", offset, b.offset, raw)
				}
				if x.lv.resend != sent {
					t.Fatalf("hold changed resend intent: got=%v want=%v", x.lv.resend, sent)
				}
				var turns int
				if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id=1`).Scan(&turns); err != nil {
					t.Fatal(err)
				}
				if (!sent && turns != 0) || (sent && turns != 1) {
					t.Fatalf("hold created a turn: %d", turns)
				}
				x.r.PrepareInitial = c.PrepareInitial
				first, err = x.r.commit(x.lv, batch{offset: b.offset})
				if err != nil || first == nil || first.Text != wantText {
					t.Fatalf("fresh evidence did not permit retained input: first=%+v err=%v", first, err)
				}
				first, err = x.r.commit(x.lv, batch{offset: b.offset})
				if err != nil || first != nil {
					t.Fatalf("initial input handed off twice: first=%+v err=%v", first, err)
				}
				if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id=1`).Scan(&turns); err != nil {
					t.Fatal(err)
				}
				if turns != 1 {
					t.Fatalf("duplicate/missing turn: %d", turns)
				}
			})
		}
	}
}

func TestSubscriptionInitialHoldDoesNotMaskOtherFailures(t *testing.T) {
	ordinary := errors.New("independent replay failure")
	for name, failure := range map[string]error{
		"ordinary":          ordinary,
		"generic-unchecked": core.ErrMachineUnchecked,
		"joined":            errors.Join(core.ErrInitialEvidenceUnavailable, ordinary),
		"joined-refusal":    errors.Join(core.ErrInitialEvidenceUnavailable, core.ErrForbidden, ordinary),
		"wrapped":           fmt.Errorf("independent operation: %w", core.ErrInitialEvidenceUnavailable),
	} {
		t.Run(name, func(t *testing.T) {
			x, _ := subscriptionProbeReader(t)
			x.lv.resend = true
			x.r.RevalidateInitial = func(context.Context, *store.Tx, int64) error { return failure }
			x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
			b := x.r.read(x.lv)
			if b.err != nil {
				t.Fatal(b.err)
			}
			first, err := x.r.commit(x.lv, b)
			if first != nil || !errors.Is(err, failure) {
				t.Fatalf("masked failure: first=%+v err=%v", first, err)
			}
			var offset int64
			var state, raw string
			if err := x.r.Store.DB.QueryRow(`SELECT log_offset,state,first_input FROM sessions WHERE id=1`).Scan(&offset, &state, &raw); err != nil {
				t.Fatal(err)
			}
			if offset != 0 || state != "creating" || raw == "" || !x.lv.resend || x.lv.seq != 0 {
				t.Fatalf("failed transaction published state: offset=%d state=%s raw=%q resend=%v seq=%d", offset, state, raw, x.lv.resend, x.lv.seq)
			}
		})
	}
}

func TestSubscriptionInitialArchiveFailureRollsBackBatch(t *testing.T) {
	for _, boundary := range []string{"handoff", "write"} {
		t.Run(boundary, func(t *testing.T) {
			x, c := subscriptionProbeReader(t)
			c.Subscriptions = &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return false }}
			if _, err := x.r.Store.DB.Exec(`CREATE TRIGGER refuse_archive BEFORE INSERT ON machine_rejected_inputs BEGIN SELECT RAISE(ABORT,'archive unavailable'); END`); err != nil {
				t.Fatal(err)
			}
			x.lv.resend = true
			var err error
			if boundary == "handoff" {
				x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
				b := x.r.read(x.lv)
				if b.err != nil {
					t.Fatal(b.err)
				}
				var first *firstInput
				first, err = x.r.commit(x.lv, b)
				if first != nil {
					t.Fatalf("failed archive handed off input: %+v", first)
				}
			} else {
				err = x.r.revalidateActions(x.lv, agent.Actions{Inputs: []string{firstInputID}, Write: [][]byte{[]byte("input")}})
			}
			if err == nil || !strings.Contains(err.Error(), "archive unavailable") {
				t.Fatalf("archive error masked: %v", err)
			}
			var offset int64
			var raw string
			if err := x.r.Store.DB.QueryRow(`SELECT log_offset,first_input FROM sessions WHERE id=1`).Scan(&offset, &raw); err != nil {
				t.Fatal(err)
			}
			if offset != 0 || !strings.Contains(raw, "preserve initial payload") || !x.lv.resend {
				t.Fatalf("archive failure lost work: offset=%d raw=%q resend=%v", offset, raw, x.lv.resend)
			}
		})
	}
}

func TestSubscriptionInitialWriteRequiresFreshObservation(t *testing.T) {
	x, c := subscriptionProbeReader(t)
	probes := 0
	c.Subscriptions = &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { probes++; return probes == 1 }}
	x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	first, err := x.r.commit(x.lv, b)
	if err != nil || first == nil {
		t.Fatalf("handoff: first=%+v err=%v", first, err)
	}
	err = x.r.revalidateActions(x.lv, agent.Actions{Inputs: []string{firstInputID}, Write: [][]byte{[]byte("input")}})
	if !errors.Is(err, core.ErrForbidden) || probes != 2 {
		t.Fatalf("handoff evidence reused for write: probes=%d err=%v", probes, err)
	}
	var raw, archived string
	if err := x.r.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Store.DB.QueryRow(`SELECT data FROM machine_rejected_inputs WHERE session_id=1`).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if raw != "" || !strings.Contains(archived, "preserve initial payload") {
		t.Fatalf("refused write lost input: raw=%q archived=%q", raw, archived)
	}
}

func TestSubscriptionInitialHoldDoesNotMaskLaterDatabaseFailure(t *testing.T) {
	x, _ := subscriptionProbeReader(t)
	x.lv.resend = true
	x.r.RevalidateInitial = func(ctx context.Context, tx *store.Tx, sid int64) error {
		// Fault injection in this isolated transaction: endAside's subsequent read
		// must fail. The whole transaction, including this deletion, must roll back.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, sid); err != nil {
			return err
		}
		return core.ErrInitialEvidenceUnavailable
	}
	x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	first, err := x.r.commit(x.lv, b)
	if err == nil || first != nil {
		t.Fatalf("later database failure masked: first=%+v err=%v", first, err)
	}
	var offset int64
	var raw string
	if err := x.r.Store.DB.QueryRow(`SELECT log_offset,first_input FROM sessions WHERE id=1`).Scan(&offset, &raw); err != nil {
		t.Fatal(err)
	}
	if offset != 0 || raw == "" || !x.lv.resend {
		t.Fatalf("failed held batch published state: offset=%d raw=%q resend=%v", offset, raw, x.lv.resend)
	}
}

func TestSubscriptionInitialFailedCommitDoesNotPublishHandoff(t *testing.T) {
	x, c := subscriptionProbeReader(t)
	c.Subscriptions = &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return true }}
	if _, err := x.r.Store.DB.Exec(`CREATE TRIGGER refuse_first_marker BEFORE UPDATE OF first_input ON sessions WHEN NEW.first_input LIKE '%"sent":true%' BEGIN SELECT RAISE(ABORT,'initial marker unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	x.lv.resend = true
	x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	first, err := x.r.commit(x.lv, b)
	if err == nil || !strings.Contains(err.Error(), "initial marker unavailable") || first != nil {
		t.Fatalf("failed commit published handoff: first=%+v err=%v", first, err)
	}
	var offset int64
	var turns int
	if err := x.r.Store.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=1`).Scan(&offset); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id=1`).Scan(&turns); err != nil {
		t.Fatal(err)
	}
	if offset != 0 || turns != 0 || !x.lv.resend {
		t.Fatalf("failed commit changed state: offset=%d turns=%d resend=%v", offset, turns, x.lv.resend)
	}
}

func TestSubscriptionInitialWriteDoesNotCommitJoinedFailure(t *testing.T) {
	x, _ := subscriptionProbeReader(t)
	failure := errors.Join(core.ErrInitialEvidenceUnavailable, core.ErrForbidden, errors.New("independent write failure"))
	x.r.RevalidateInitial = func(ctx context.Context, tx *store.Tx, sid int64) error {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET log_offset=123 WHERE id=?`, sid); err != nil {
			return err
		}
		return failure
	}
	err := x.r.revalidateActions(x.lv, agent.Actions{Inputs: []string{firstInputID}, Write: [][]byte{[]byte("input")}})
	if !errors.Is(err, failure) {
		t.Fatalf("write failure hidden: %v", err)
	}
	var offset int64
	if err := x.r.Store.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=1`).Scan(&offset); err != nil {
		t.Fatal(err)
	}
	if offset != 0 {
		t.Fatalf("joined write failure committed transaction: offset=%d", offset)
	}
}
