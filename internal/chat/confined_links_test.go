package chat

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestConfinementUsesTheSourceThreadAcrossLinks(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindOrdinary, control.KindSupervisor, control.KindConversation, control.KindLookup} {
		t.Run(string(kind), func(t *testing.T) {
			a := surface.Conversation{Channel: "c1", Thread: "own"}
			b := surface.Conversation{Channel: "another-scope", Thread: "mirror"}
			st := newThread(t, t.TempDir(), map[string][]surface.Conversation{"f": {a, b}})
			defer st.Close()
			if _, err := st.DB.Exec(`UPDATE threads SET kind = ?, confined = ? WHERE id = 7`, kind, kind.Confined()); err != nil {
				t.Fatal(err)
			}
			roots := map[string][]string{"c1": {"https://forge.example/acme/source"}, "another-scope": {"https://forge.example/acme/destination"}}
			o := &Outbox{Store: st}
			rows, err := st.DB.Query(`SELECT id FROM links ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			var links []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				links = append(links, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			for _, link := range links {
				p, err := o.confinement(ctx, link, roots)
				if err != nil || (p != nil) != kind.Confined() {
					t.Fatalf("policy = %+v, %v for %s", p, err, kind)
				}
				if p != nil && !reflect.DeepEqual(p.Repositories, roots["c1"]) {
					t.Fatalf("destination widened source policy: %+v", p)
				}
			}
			if p, err := o.confinement(ctx, 0, roots); err != nil || p != nil {
				t.Fatalf("unlinked daemon policy = %+v, %v", p, err)
			}
			if p, err := o.confinement(ctx, 999, roots); err == nil || p != nil {
				t.Fatal("missing source must not fall back to ordinary delivery")
			}
		})
	}
}

// Every post and edit of a confined thread reaches the driver with the source
// scope's policy, also in a mirror link of another scope's channel; ordinary
// and unlinked output reach it without one.
func TestConfinedRowsReachTheDriverWithTheSourcePolicy(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindOrdinary, control.KindConversation} {
		t.Run(string(kind), func(t *testing.T) {
			a := surface.Conversation{Channel: "c1", Thread: "own"}
			b := surface.Conversation{Channel: "another-scope", Thread: "mirror"}
			dm := surface.Conversation{Channel: "direct"}
			st := newThread(t, t.TempDir(), map[string][]surface.Conversation{"f": {a, b}})
			defer st.Close()
			if _, err := st.DB.Exec(`UPDATE threads SET kind = ?, confined = ? WHERE id = 7`, kind, kind.Confined()); err != nil {
				t.Fatal(err)
			}
			d := fake.New()
			roots := map[string][]string{"c1": {"https://forge.example/acme/source"}, "another-scope": {"https://forge.example/acme/destination"}}
			o := &Outbox{Store: st, Client: "f", Driver: d, Repositories: roots}
			defer run(t, o)()
			rows := []Row{row(1, 0, a, "https://outside.example/x"), row(1, 0, b, "https://outside.example/x"), row(2, 0, dm, "https://outside.example/x"),
				{Event: 3, Conv: a, Op: Edit, Target: &RowKey{Event: 1}, Message: surface.Message{Text: "https://outside.example/y"}}}
			for _, r := range rows {
				if err := o.Write(ctx, r); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(t, "the rows done", func() bool {
				var n int
				st.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE state = 'sent'`).Scan(&n)
				return n == len(rows)
			})
			for _, conv := range []surface.Conversation{a, b, dm} {
				calls := d.Calls(conv)
				if len(calls) == 0 {
					t.Fatalf("nothing delivered in %v", conv)
				}
				for _, c := range calls {
					want := kind.Confined() && conv != dm
					if (c.Message.Confined != nil) != want {
						t.Fatalf("%s in %v: policy %+v, want confined %v", c.Op, conv, c.Message.Confined, want)
					}
					if want && !reflect.DeepEqual(c.Message.Confined.Repositories, roots["c1"]) {
						t.Fatalf("%s in %v: policy %+v is not the source scope's", c.Op, conv, c.Message.Confined)
					}
				}
			}
			if calls := d.Calls(a); len(calls) != 2 || calls[1].Op != fake.OpEdit {
				t.Fatalf("calls in the own link %+v", calls)
			}
		})
	}
}
