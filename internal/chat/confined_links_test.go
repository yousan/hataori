package chat

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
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
