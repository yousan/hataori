package chat

// Measurements of the sender's row lookups (state, pendingRows,
// pendingConvs) on a synthetic outbox with retained message history, for
// #2541. The data is made up here, in a temporary store; it is never a copy
// of a deployment's database. The record of what was measured is
// docs/notes/database-outbox-2541.md.
//
// Normal tests use a small history. The benchmarks are opt-in by -bench;
// larger sizes are opt-in by HATAORI_OUTBOX_BENCH_SIZES, a comma-separated
// list of retained-history row counts.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const (
	roClient = "front"     // the front end whose rows are looked up
	roOther  = "elsewhere" // another front end in the same database
	roBase   = 10_000_000  // events of the fixed rows, after every history event
)

var (
	// roTarget is the conversation the lookups name; it also holds the
	// largest share of the history (conversation 0).
	roTarget = surface.Conversation{Channel: "ch-1", Thread: "th-1"}
	// roSibling shares the target's channel, roCross its thread name.
	roSibling = surface.Conversation{Channel: "ch-1", Thread: "th-sibling"}
	roCross   = surface.Conversation{Channel: "ch-cross", Thread: "th-1"}
	// roOnlyOther has pending rows of roOther only.
	roOnlyOther = surface.Conversation{Channel: "ch-only-other", Thread: "th-only-other"}
)

// roRow is one row as it is inserted.
type roRow struct {
	client string
	conv   surface.Conversation
	link   int64
	event  uint64
	part   int
	state  string
	ref    string
}

// The links of the fixed rows' conversations. History conversation k has
// link k+1, so the target's (k = 0) is 1. No links rows exist: the lookups
// do not read them.
const (
	roTargetLink  = 1
	roSiblingLink = 1_000_001
	roCrossLink   = 1_000_002
	roOnlyLink    = 1_000_003
)

// roFixed are the rows every fixture holds, in insertion (id) order. Their
// order is chosen so that a lookup that loses a guard finds a wrong row
// first: decoys come before the row a lookup wants, and the target's
// pending rows are inserted out of their event order.
func roFixed() []roRow {
	t := func(event uint64, part int, state, ref string) roRow {
		return roRow{roClient, roTarget, roTargetLink, roBase + event, part, state, ref}
	}
	return []roRow{
		// The target's pending rows, out of order.
		t(30, 0, "pending", ""),
		t(10, 1, "pending", ""),
		t(20, 0, "pending", ""),
		t(10, 0, "pending", ""),
		// Finished rows of the target.
		t(5, 0, "sent", "m-5"),
		t(5, 1, "dropped", ""),
		t(6, 0, "cancelled", ""),
		// Decoys of the key the state lookup wants, (40, 1): the same key
		// in the sibling, the cross conversation and the other client, and
		// the target's rows of the same event or the same part.
		{roClient, roSibling, roSiblingLink, roBase + 40, 1, "sent", "m-sibling"},
		{roClient, roCross, roCrossLink, roBase + 40, 1, "sent", "m-cross"},
		{roOther, roTarget, roTargetLink, roBase + 40, 1, "sent", "m-other-client"},
		t(40, 0, "pending", ""),
		t(39, 1, "dropped", ""),
		t(40, 1, "sent", "m-target"),
		// Keys that exist only outside the target, all pending.
		{roOther, roTarget, roTargetLink, roBase + 50, 0, "pending", ""},
		{roClient, roSibling, roSiblingLink, roBase + 51, 0, "pending", ""},
		{roClient, roCross, roCrossLink, roBase + 52, 0, "pending", ""},
		{roOther, roOnlyOther, roOnlyLink, roBase + 60, 0, "pending", ""},
	}
}

// roWantPending is the target's pending rows in the order they are sent.
var roWantPending = []RowKey{{roBase + 10, 0}, {roBase + 10, 1}, {roBase + 20, 0}, {roBase + 30, 0}, {roBase + 40, 0}}

// roWantConvs is every conversation with a pending row of roClient, sorted
// by roCompareConv.
var roWantConvs = []surface.Conversation{roTarget, roSibling, roCross}

// roHistory returns retained-history row i of n. Every event has three
// parts. One event in five is roOther's, half of those still pending, as
// in a front end that no longer sends; the rest are roClient's: eight in
// ten sent, one dropped, one cancelled, never pending. Events are spread
// over the conversations round robin; conversation 0 is the target.
func roHistory(i, n int) roRow {
	convs := max(4, n/200)
	event := i/3 + 1
	k := (i / 3) % convs
	r := roRow{client: roClient, link: int64(k + 1), event: uint64(event), part: i % 3,
		conv: surface.Conversation{Channel: "ch-" + strconv.Itoa(k%7+1), Thread: "th-" + strconv.Itoa(k+1)}}
	switch {
	case event%5 == 4:
		r.client, r.state = roOther, "sent"
		if event%2 == 0 {
			r.state = "pending"
		}
	case i%10 == 8:
		r.state = "dropped"
	case i%10 == 9:
		r.state = "cancelled"
	default:
		r.state = "sent"
	}
	if r.state == "sent" {
		r.ref = "m-" + strconv.Itoa(i)
	}
	return r
}

// roText is a message body of a typical short reply's size.
var roText = strings.Repeat("retained history ", 8)

// roBuild writes a fixture with history rows of retained history under
// root and closes it. The fixed rows come after half of the history, so
// neither end of the table holds them.
func roBuild(tb testing.TB, root string, history int) {
	tb.Helper()
	st := roOpen(tb, root)
	defer st.Close()
	err := st.Update(context.Background(), func(tx *store.Tx) error {
		ins, err := tx.PrepareContext(context.Background(), `INSERT INTO chat_outbox
			(client, event, part, channel, thread, message, decoration, state, failures, ref, created_at, sent_at, link)
			VALUES (?, ?, ?, ?, ?, ?, 0, ?, 0, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		put := func(r roRow) error {
			msg := `{"text":` + strconv.Quote(roText+r.ref) + `}`
			created := int64(1_700_000_000_000) + int64(r.event)
			var sent sql.NullInt64
			if r.state == "sent" {
				sent = sql.NullInt64{Int64: created + 500, Valid: true}
			}
			_, err := ins.ExecContext(context.Background(), r.client, r.event, r.part, r.conv.Channel, r.conv.Thread,
				msg, r.state, r.ref, created, sent, r.link)
			return err
		}
		for i := 0; i < history; i++ {
			if i == history/2 {
				for _, r := range roFixed() {
					if err := put(r); err != nil {
						return err
					}
				}
			}
			if err := put(roHistory(i, history)); err != nil {
				return err
			}
		}
		if history == 0 {
			for _, r := range roFixed() {
				if err := put(r); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
}

func roOpen(tb testing.TB, root string) *store.Store {
	tb.Helper()
	if err := os.MkdirAll(root+"/state", 0o700); err != nil {
		tb.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		tb.Fatal(err)
	}
	return st
}

// roReopened builds a fixture and returns it opened again, as a daemon
// finds it after a restart, with an outbox of roClient on it.
func roReopened(tb testing.TB, history int) (*store.Store, *Outbox, *fake.Driver) {
	tb.Helper()
	root := tb.TempDir()
	roBuild(tb, root, history)
	st := roOpen(tb, root)
	tb.Cleanup(func() { st.Close() })
	d := fake.New()
	o := &Outbox{Store: st, Client: roClient, Driver: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	o.init()
	return st, o, d
}

// roSnapshot is every outbox row, in id order.
func roSnapshot(tb testing.TB, st *store.Store) string {
	tb.Helper()
	rows, err := st.DB.Query(`SELECT id, client, event, part, channel, thread, message, decoration, state, failures,
		ref, created_at, coalesce(sent_at, -1), link, hook, coalesce(hook_text, '') FROM chat_outbox ORDER BY id`)
	if err != nil {
		tb.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			tb.Fatal(err)
		}
		fmt.Fprintln(&b, vals...)
	}
	if err := rows.Err(); err != nil {
		tb.Fatal(err)
	}
	return b.String()
}

var roSizes = []int{0, 600}

// TestRetainedOutboxStateLookup checks state on a reopened store: the
// target's row by its exact conversation and key, and "" for a key that
// exists only in another client, channel, thread, event or part.
// Removing any of state's client, channel, thread, event or part guards
// makes it fail.
func TestRetainedOutboxStateLookup(t *testing.T) {
	for _, n := range roSizes {
		t.Run(fmt.Sprintf("history=%d", n), func(t *testing.T) {
			_, o, _ := roReopened(t, n)
			cases := []struct {
				name  string
				key   RowKey
				state string
				ref   string
			}{
				{"sent target", RowKey{roBase + 40, 1}, "sent", "m-target"},
				{"pending of the same event", RowKey{roBase + 40, 0}, "pending", ""},
				{"dropped of the same part", RowKey{roBase + 39, 1}, "dropped", ""},
				{"sent earlier", RowKey{roBase + 5, 0}, "sent", "m-5"},
				{"cancelled", RowKey{roBase + 6, 0}, "cancelled", ""},
				{"missing part", RowKey{roBase + 40, 2}, "", ""},
				{"missing event", RowKey{roBase + 41, 1}, "", ""},
				{"only the other client's", RowKey{roBase + 50, 0}, "", ""},
				{"only the sibling thread's", RowKey{roBase + 51, 0}, "", ""},
				{"only the cross channel's", RowKey{roBase + 52, 0}, "", ""},
			}
			for _, c := range cases {
				state, ref, err := o.state(ctx, roTarget, c.key)
				if err != nil {
					t.Fatalf("%s: state %v: %v", c.name, c.key, err)
				}
				want := surface.MessageRef{}
				if c.state != "" {
					want = surface.MessageRef{Conv: roTarget, ID: c.ref}
				}
				if state != c.state || ref != want {
					t.Errorf("%s: state %v = %q, %+v; want %q, %+v", c.name, c.key, state, ref, c.state, want)
				}
			}
		})
	}
}

// TestRetainedOutboxPendingRows checks pendingRows on a reopened store:
// exactly the target's pending rows of roClient, in event and part order,
// although they were written out of it. Removing its client, channel,
// thread or state guard, or its order, makes it fail.
func TestRetainedOutboxPendingRows(t *testing.T) {
	for _, n := range roSizes {
		t.Run(fmt.Sprintf("history=%d", n), func(t *testing.T) {
			_, o, _ := roReopened(t, n)
			rows, err := o.pendingRows(ctx, roTarget)
			if err != nil {
				t.Fatal(err)
			}
			var got []RowKey
			for _, r := range rows {
				got = append(got, RowKey{r.event, r.part})
			}
			if !slices.Equal(got, roWantPending) {
				t.Fatalf("pending rows %v, want %v", got, roWantPending)
			}
			for _, c := range []surface.Conversation{roSibling, roCross} {
				rows, err := o.pendingRows(ctx, c)
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != 1 {
					t.Errorf("%v: %d pending rows, want 1", c, len(rows))
				}
			}
			if rows, err := o.pendingRows(ctx, roOnlyOther); err != nil || len(rows) != 0 {
				t.Errorf("a conversation with only another client's rows: %d pending rows, %v; want none", len(rows), err)
			}
		})
	}
}

// TestRetainedOutboxPendingConvs checks pendingConvs on a reopened store:
// exactly the conversations with a pending row of roClient, none with only
// finished history or only another client's pending rows. Removing its
// client or state guard makes it fail.
func TestRetainedOutboxPendingConvs(t *testing.T) {
	for _, n := range roSizes {
		t.Run(fmt.Sprintf("history=%d", n), func(t *testing.T) {
			_, o, _ := roReopened(t, n)
			convs, err := o.pendingConvs(ctx)
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(convs, roCompareConv)
			if !slices.Equal(convs, roWantConvs) {
				t.Fatalf("pending conversations %v, want %v", convs, roWantConvs)
			}
		})
	}
}

func roCompareConv(a, b surface.Conversation) int {
	if c := strings.Compare(a.Channel, b.Channel); c != 0 {
		return c
	}
	return strings.Compare(a.Thread, b.Thread)
}

// TestRetainedOutboxCancelledContext checks that the lookups and the
// sender, called with a context that has ended, return its error without
// waiting for the store's only connection, post nothing and change no row.
func TestRetainedOutboxCancelledContext(t *testing.T) {
	st, o, d := roReopened(t, 600)
	before := roSnapshot(t, st)
	done, cancel := context.WithCancel(context.Background())
	cancel()

	lookups := func() {
		t.Helper()
		if _, _, err := o.state(done, roTarget, RowKey{roBase + 40, 1}); !errors.Is(err, context.Canceled) {
			t.Errorf("state: %v, want %v", err, context.Canceled)
		}
		if _, err := o.pendingRows(done, roTarget); !errors.Is(err, context.Canceled) {
			t.Errorf("pendingRows: %v, want %v", err, context.Canceled)
		}
		if _, err := o.pendingConvs(done); !errors.Is(err, context.Canceled) {
			t.Errorf("pendingConvs: %v, want %v", err, context.Canceled)
		}
		if err := o.Run(done); !errors.Is(err, context.Canceled) {
			t.Errorf("Run: %v, want %v", err, context.Canceled)
		}
	}
	roReturns(t, "lookups with the connection free", lookups)

	// The same while something else holds the only connection: a lookup
	// that waited for it would never return.
	held, err := st.DB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Released on a failure too, before the store's cleanup closes it,
	// which waits for every connection.
	t.Cleanup(func() { held.Close() })
	roReturns(t, "lookups with the connection held", lookups)
	held.Close()

	for _, c := range []surface.Conversation{roTarget, roSibling, roCross} {
		if calls := d.Calls(c); len(calls) != 0 {
			t.Errorf("%v: the driver was called %+v", c, calls)
		}
	}
	if after := roSnapshot(t, st); after != before {
		t.Errorf("the outbox changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// roReturns runs fn and fails if it has not returned after a minute. It is
// a guard against a lookup that hangs, not a measure of speed.
func roReturns(t *testing.T, what string, fn func()) {
	t.Helper()
	ended := make(chan struct{})
	go func() { defer close(ended); fn() }()
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Fatalf("%s did not return", what)
	}
}

// roQuery is a copy of one of the sender's queries, for EXPLAIN QUERY
// PLAN; TestRetainedOutboxQueriesAreTheSenders keeps it equal to the
// sender's.
type roQuery struct {
	name string
	sql  string
	args []any
}

var roQueries = []roQuery{
	{"state", `SELECT state, channel, thread, ref FROM chat_outbox WHERE client = ? AND channel = ? AND thread = ? AND event = ? AND part = ?`,
		[]any{roClient, roTarget.Channel, roTarget.Thread, roBase + 40, 1}},
	{"pendingRows", `SELECT id, event, part, message, decoration, failures, link, hook, hook_text FROM chat_outbox INDEXED BY chat_outbox_pending WHERE client = ? AND channel = ? AND thread = ? AND state = 'pending' ORDER BY event, part`,
		[]any{roClient, roTarget.Channel, roTarget.Thread}},
	{"pendingConvs", `SELECT DISTINCT channel, thread FROM chat_outbox WHERE client = ? AND state = 'pending'`,
		[]any{roClient}},
	// The per-send lookups of one conversation's history (#2638).
	{"cardRetry", `SELECT max(json_extract(message,'$.retry_at')) FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND (event=? OR json_extract(message,'$.target.event')=?)`,
		[]any{roClient, roTarget.Channel, roTarget.Thread, roBase + 40, roBase + 40}},
	{"cardLastEdit", `SELECT max(sent_at) FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND state='sent' AND json_extract(message,'$.op')='edit' AND json_extract(message,'$.target.event')=? AND json_extract(message,'$.target.part')=?`,
		[]any{roClient, roTarget.Channel, roTarget.Thread, roBase + 40, 1}},
	{"laterEdit", `SELECT count(*) FROM chat_outbox WHERE client = ? AND channel = ? AND thread = ? AND json_extract(message, '$.op') = 'edit' AND json_extract(message, '$.target.event') = ? AND json_extract(message, '$.target.part') = ? AND (event > ? OR (event = ? AND part > ?))`,
		[]any{roClient, roTarget.Channel, roTarget.Thread, roBase + 40, 1, roBase + 40, roBase + 40, 1}},
	{"laterLamp", `SELECT count(*) FROM chat_outbox WHERE client = ? AND channel = ? AND thread = ? AND json_extract(message, '$.lit') = ? AND (event > ? OR (event = ? AND part > ?))`,
		[]any{roClient, roTarget.Channel, roTarget.Thread, "working", roBase + 40, roBase + 40, 1}},
}

// roHistoryQueries are the roQueries that read one conversation's sent
// rows as well as its pending ones (#2638).
var roHistoryQueries = []string{"cardRetry", "cardLastEdit", "laterEdit", "laterLamp"}

var roSpace = regexp.MustCompile(`\s+`)

// TestRetainedOutboxQueriesAreTheSenders checks that the queries whose
// plans the benchmark records are the ones outbox.go runs.
func TestRetainedOutboxQueriesAreTheSenders(t *testing.T) {
	src, err := os.ReadFile("outbox.go")
	if err != nil {
		t.Fatal(err)
	}
	flat := roSpace.ReplaceAllString(string(src), " ")
	for _, q := range roQueries {
		if !strings.Contains(flat, roSpace.ReplaceAllString(q.sql, " ")) {
			t.Errorf("%s: outbox.go does not run %s", q.name, q.sql)
		}
	}
}

// TestRetainedOutboxPendingRowsPlan checks that pendingRows, on a reopened
// store with retained history and no table statistics, searches the
// partial pending index by the whole conversation and does not walk the
// client's rows in the unique index (#2541).
func TestRetainedOutboxPendingRowsPlan(t *testing.T) {
	st, _, _ := roReopened(t, 600)
	for _, p := range roPlans(t, st) {
		if !strings.HasPrefix(p, "pendingRows: ") {
			continue
		}
		if !strings.Contains(p, "USING INDEX chat_outbox_pending (client=? AND channel=? AND thread=?)") ||
			strings.Contains(p, "sqlite_autoindex_chat_outbox") {
			t.Fatalf("plan %q; want a search of chat_outbox_pending by client, channel and thread", p)
		}
		return
	}
	t.Fatal("no plan for pendingRows")
}

// TestRetainedOutboxHistoryLookupsPlan checks that the sender's per-send
// lookups of a conversation's history, on a reopened store with retained
// history and no table statistics, search the conversation index by the
// whole conversation and do not walk the client's rows in the unique index
// (#2638).
func TestRetainedOutboxHistoryLookupsPlan(t *testing.T) {
	st, _, _ := roReopened(t, 600)
	plans := roPlans(t, st)
	for _, name := range roHistoryQueries {
		found := false
		for _, p := range plans {
			if !strings.HasPrefix(p, name+": ") {
				continue
			}
			found = true
			if !strings.Contains(p, "USING INDEX chat_outbox_conversation (client=? AND channel=? AND thread=?") ||
				strings.Contains(p, "sqlite_autoindex_chat_outbox") {
				t.Errorf("plan %q; want a search of chat_outbox_conversation by client, channel and thread", p)
			}
		}
		if !found {
			t.Errorf("no plan for %s", name)
		}
	}
}

// roPlans returns EXPLAIN QUERY PLAN of each of the sender's queries.
func roPlans(tb testing.TB, st *store.Store) []string {
	tb.Helper()
	var out []string
	for _, q := range roQueries {
		rows, err := st.DB.Query("EXPLAIN QUERY PLAN "+q.sql, q.args...)
		if err != nil {
			tb.Fatal(err)
		}
		var steps []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				tb.Fatal(err)
			}
			steps = append(steps, detail)
		}
		rows.Close()
		out = append(out, q.name+": "+strings.Join(steps, "; "))
	}
	return out
}

// roBenchSizes is the retained-history sizes to measure: a small default,
// or HATAORI_OUTBOX_BENCH_SIZES.
func roBenchSizes(b *testing.B) []int {
	env := os.Getenv("HATAORI_OUTBOX_BENCH_SIZES")
	if env == "" {
		return []int{1_000, 10_000}
	}
	var out []int
	for _, f := range strings.Split(env, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 0 {
			b.Fatalf("HATAORI_OUTBOX_BENCH_SIZES: %q is not a row count", f)
		}
		out = append(out, n)
	}
	return out
}

// BenchmarkRetainedOutboxLookups measures the sender's lookups at each
// retained-history size, on a reopened store, with the fixture built
// before the timer starts. Besides time and allocations it reports the
// waits for the store's only connection (database/sql's WaitCount and
// WaitDuration) per lookup: the serial runs have no one to wait for, so
// their time is the lookup's own work; the parallel runs show how much of
// the time is waiting for the connection.
func BenchmarkRetainedOutboxLookups(b *testing.B) {
	for _, n := range roBenchSizes(b) {
		b.Run(fmt.Sprintf("history=%d", n), func(b *testing.B) {
			st, o, _ := roReopened(b, n)
			for _, p := range roPlans(b, st) {
				b.Log(p)
			}
			lookups := []struct {
				name string
				fn   func() error
			}{
				{"state=hit", func() error {
					s, _, err := o.state(ctx, roTarget, RowKey{roBase + 40, 1})
					if err == nil && s != "sent" {
						err = fmt.Errorf("state %q", s)
					}
					return err
				}},
				{"state=miss", func() error {
					s, _, err := o.state(ctx, roTarget, RowKey{roBase + 41, 1})
					if err == nil && s != "" {
						err = fmt.Errorf("state %q", s)
					}
					return err
				}},
				{"pendingRows", func() error {
					rows, err := o.pendingRows(ctx, roTarget)
					if err == nil && len(rows) != len(roWantPending) {
						err = fmt.Errorf("%d rows", len(rows))
					}
					return err
				}},
				{"pendingConvs", func() error {
					convs, err := o.pendingConvs(ctx)
					if err == nil && len(convs) != len(roWantConvs) {
						err = fmt.Errorf("%d conversations", len(convs))
					}
					return err
				}},
			}
			for _, name := range roHistoryQueries {
				q := roQueryNamed(b, name)
				lookups = append(lookups, struct {
					name string
					fn   func() error
				}{name, func() error {
					var v sql.NullInt64
					return st.DB.QueryRowContext(ctx, q.sql, q.args...).Scan(&v)
				}})
			}
			for _, l := range lookups {
				b.Run(l.name+"/serial", func(b *testing.B) {
					roMeasure(b, st, func() {
						for i := 0; i < b.N; i++ {
							if err := l.fn(); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
				b.Run(l.name+"/parallel", func(b *testing.B) {
					roMeasure(b, st, func() {
						b.RunParallel(func(pb *testing.PB) {
							for pb.Next() {
								if err := l.fn(); err != nil {
									b.Error(err)
									return
								}
							}
						})
					})
				})
			}
		})
	}
}

// roQueryNamed returns the roQueries entry called name.
func roQueryNamed(tb testing.TB, name string) roQuery {
	tb.Helper()
	for _, q := range roQueries {
		if q.name == name {
			return q
		}
	}
	tb.Fatalf("no query %s", name)
	return roQuery{}
}

// roMeasure times loop and reports its connection waits per lookup.
func roMeasure(b *testing.B, st *store.Store, loop func()) {
	b.ReportAllocs()
	before := st.DB.Stats()
	b.ResetTimer()
	loop()
	b.StopTimer()
	after := st.DB.Stats()
	b.ReportMetric(float64(after.WaitCount-before.WaitCount)/float64(b.N), "conn-waits/op")
	b.ReportMetric(float64(after.WaitDuration-before.WaitDuration)/float64(b.N), "conn-wait-ns/op")
}
