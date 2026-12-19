package chat

import (
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestRefusedLoneCardIsDroppedWithItsEdits(t *testing.T) {
	for _, limit := range []int{1, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			st := openStore(t, t.TempDir())
			defer st.Close()
			d := fake.New()
			d.Fail(fake.OpPost, limit+1, fmt.Errorf("invalid card: %w", surface.ErrRefused))
			o := &Outbox{Store: st, Client: "x", Driver: d, MaxFailures: limit}
			card := row(1, 0, ta, "working")
			card.Decoration, card.Card = true, true
			if err := o.Write(ctx, card); err != nil {
				t.Fatal(err)
			}
			for attempt := 1; attempt <= limit; attempt++ {
				// Reconstruct the sender so the failure budget must survive restart.
				o = &Outbox{Store: st, Client: "x", Driver: d, MaxFailures: limit}
				o.init()
				pending, err := o.pendingRows(ctx, ta)
				if err != nil || len(pending) != 1 {
					t.Fatalf("attempt %d: pending = %+v, %v", attempt, pending, err)
				}
				if got := o.send(ctx, ta, pending[0]); got != failedPost {
					t.Fatalf("attempt %d: send = %v", attempt, got)
				}
				var state string
				var failures int
				if err := st.DB.QueryRow(`SELECT state, failures FROM chat_outbox WHERE event=1`).Scan(&state, &failures); err != nil {
					t.Fatal(err)
				}
				want := "pending"
				if attempt == limit {
					want = "dropped"
				}
				if state != want || failures != attempt {
					t.Fatalf("attempt %d: state=%s failures=%d, want %s/%d", attempt, state, failures, want, attempt)
				}
			}
			for i, text := range []string{"progress", "done"} {
				edit := row(uint64(i+2), 0, ta, text)
				edit.Decoration, edit.Card, edit.Op = true, true, Edit
				edit.Target = &RowKey{Event: card.Event, Part: card.Part}
				if err := o.Write(ctx, edit); err != nil {
					t.Fatal(err)
				}
				pending, err := o.pendingRows(ctx, ta)
				if err != nil || len(pending) != 1 {
					t.Fatalf("%s: pending = %+v, %v", text, pending, err)
				}
				if got := o.send(ctx, ta, pending[0]); got != failedPost {
					t.Fatalf("%s: send = %v", text, got)
				}
				var state string
				var failures int
				if err := st.DB.QueryRow(`SELECT state, failures FROM chat_outbox WHERE event=?`, edit.Event).Scan(&state, &failures); err != nil {
					t.Fatal(err)
				}
				if state != "dropped" || failures != 0 {
					t.Fatalf("%s: state=%s failures=%d, want dropped/0", text, state, failures)
				}
			}
			if pending, err := o.pendingRows(ctx, ta); err != nil || len(pending) != 0 {
				t.Fatalf("rows left to retry: %+v, %v", pending, err)
			}
			if calls := d.Calls(ta); len(calls) != 0 {
				t.Fatalf("unexpected delivery or edit: %+v", calls)
			}
		})
	}
}
