package runner

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/store"
)

// Each block has ten retained rows, four of which survive the current
// agent's offsets. The paths deliberately disagree with journal order.
func retainedReadBlock() []readRange {
	return []readRange{
		{path: "b", start: 10, end: 30},
		{path: "", start: 100, end: 120},
		{path: "a", start: 20, end: 40},
		{path: "@screen", start: 0, end: 20},
		{path: "", start: 99, end: 100},  // before log start
		{path: "", start: 110, end: 121}, // past log offset
		{path: "b", start: 9, end: 10},   // before file start
		{path: "a", start: 30, end: 41},  // past file offset
		{path: "missing", start: 0, end: 1},
		{path: "@screen", start: 10, end: 21}, // past screen offset
	}
}

func retainedReadProof(session, n int) (string, machineio.Source) {
	key := fmt.Sprintf("s%d-n%d", session, n)
	return "digest-" + key, machineio.Source{Handle: "handle-" + key, Generation: "generation-" + key}
}

// Only disposable SQLite state is created: no host, codec, provider or
// transcript is opened. Unrelated sessions bracket selected session 2 and
// reuse its n values, so a proof join on n alone cannot pass unnoticed.
func retainedReadFixture(t testing.TB, selectedBlocks, unrelatedBlocks int) (*Runner, *live) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	tx, err := s.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	reads, err := tx.PrepareContext(t.Context(), `INSERT INTO session_reads(session_id,n,path,start,end) VALUES(?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer reads.Close()
	proofs, err := tx.PrepareContext(t.Context(), `INSERT INTO session_read_proofs(session_id,n,digest,handle,generation) VALUES(?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer proofs.Close()
	for session := 1; session <= 3; session++ {
		exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(?,'fixture',?,'fixture','open',1,1)`, session, fmt.Sprint(session))
		exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,log_start,log_offset,screen_offset) VALUES(?,?,'fixture','idle',1,1,100,120,20)`, session, session)
		exec(`INSERT INTO session_files(session_id,path,start,offset) VALUES(?,'a',20,40),(?,'b',10,30)`, session, session)
		blocks := unrelatedBlocks
		if session == 2 {
			blocks = selectedBlocks
		}
		block := retainedReadBlock()
		// Reverse insertion order to distinguish the journal key from rowid.
		for n := blocks * len(block); n > 0; n-- {
			rd := block[(n-1)%len(block)]
			if _, err := reads.ExecContext(t.Context(), session, n, rd.path, rd.start, rd.end); err != nil {
				t.Fatal(err)
			}
			// Selected proofs are sparse; unrelated proofs include every n.
			if session != 2 || n%2 == 1 {
				digest, source := retainedReadProof(session, n)
				if _, err := proofs.ExecContext(t.Context(), session, n, digest, source.Handle, source.Generation); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	s = reopened
	lv := &live{id: 2, files: map[string]int64{}}
	if err := s.DB.QueryRow(`SELECT log_start,log_offset,screen_offset FROM sessions WHERE id=2`).Scan(&lv.start, &lv.offset, &lv.seenTo); err != nil {
		t.Fatal(err)
	}
	rows, err := s.DB.Query(`SELECT path,offset FROM session_files WHERE session_id=2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var offset int64
		if err := rows.Scan(&path, &offset); err != nil {
			t.Fatal(err)
		}
		lv.files[path] = offset
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return &Runner{Store: s}, lv
}

func checkRetainedReads(t testing.TB, r *Runner, lv *live, blocks int) {
	t.Helper()
	starts, got, err := r.storedReads(lv)
	if err != nil {
		t.Fatal(err)
	}
	if want := (map[string]int64{"": 100, "a": 20, "b": 10}); !reflect.DeepEqual(starts, want) {
		t.Fatalf("starts = %v, want %v", starts, want)
	}
	var want []readRange
	for block := 0; block < blocks; block++ {
		// Explicit accepted positions, independent of storedReads' predicates.
		for i, rd := range []readRange{{path: "b", start: 10, end: 30}, {path: "", start: 100, end: 120}, {path: "a", start: 20, end: 40}, {path: "@screen", start: 0, end: 20}} {
			if i == 0 || i == 2 {
				rd.digest, rd.source = retainedReadProof(2, block*10+i+1)
			}
			rd.source.Name = rd.path
			want = append(want, rd)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("retained ranges (order, offsets, session and proofs):\ngot  %+v\nwant %+v", got, want)
	}
}

func TestRetainedReadsReopened(t *testing.T) {
	for _, size := range []struct{ selected, unrelated int }{{0, 2}, {2, 0}, {2, 3}} {
		t.Run(fmt.Sprintf("selected_%d_unrelated_%d", size.selected*10, size.unrelated*20), func(t *testing.T) {
			r, lv := retainedReadFixture(t, size.selected, size.unrelated)
			checkRetainedReads(t, r, lv, size.selected)
		})
	}
}

// Extract the literal queries from the actual method so diagnostic plans
// cannot silently describe a stale test-only copy of its SQL.
// Embedding also works in test binaries built with -trimpath.
//
//go:embed runner.go
var retainedReadRunnerSource string

func retainedReadQueries(t testing.TB) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "runner.go", retainedReadRunnerSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	var queries []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "storedReads" {
			continue
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Query" {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				t.Fatal("storedReads query is no longer a literal; update plan extraction")
			}
			query, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			queries = append(queries, query)
			return true
		})
	}
	if len(queries) != 2 || !strings.Contains(queries[1], "session_read_proofs") {
		t.Fatalf("storedReads query shape changed: %v", queries)
	}
	return queries
}

func logRetainedReadPlans(t testing.TB, r *Runner) {
	t.Helper()
	for _, query := range retainedReadQueries(t) {
		t.Logf("SQL: %s", query)
		rows, err := r.Store.DB.Query("EXPLAIN QUERY PLAN "+query, 2)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			t.Logf("plan: %d %d %s", id, parent, detail)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetainedReadsQueryPlans(t *testing.T) {
	r, _ := retainedReadFixture(t, 2, 3)
	logRetainedReadPlans(t, r)
}

// Run explicitly with -run '^$' -bench '^BenchmarkRetainedReads$' -benchmem.
// Setup, reopen, correctness check and EXPLAIN are outside the timer.
func BenchmarkRetainedReads(b *testing.B) {
	for _, size := range []struct{ selected, unrelated int }{
		{1, 0}, {1, 100}, {1, 10000}, // fixed selected history
		{100, 0}, {10000, 0}, // growing selected history
		{100, 10000}, // both dimensions
	} {
		b.Run(fmt.Sprintf("selected_%d_unrelated_%d", size.selected*10, size.unrelated*20), func(b *testing.B) {
			b.StopTimer()
			r, lv := retainedReadFixture(b, size.selected, size.unrelated)
			checkRetainedReads(b, r, lv, size.selected)
			logRetainedReadPlans(b, r)
			b.ReportAllocs()
			b.ResetTimer()
			b.StartTimer()
			for i := 0; i < b.N; i++ {
				_, ranges, err := r.storedReads(lv)
				if err != nil || len(ranges) != size.selected*4 {
					b.Fatalf("ranges=%d err=%v", len(ranges), err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(size.selected*10), "selected-rows")
			b.ReportMetric(float64(size.unrelated*20), "unrelated-rows")
			b.ReportMetric(float64(size.selected*10+size.unrelated*20), "total-rows")
			b.ReportMetric(float64(size.selected*5+size.unrelated*20), "proof-rows")
			b.ReportMetric(6, "file-rows")
		})
	}
}
