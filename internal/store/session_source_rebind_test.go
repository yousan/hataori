package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The local session's events file, as it was named before its root was
// copied to another filesystem and as the copy is named now.
var (
	rebindOld  = SourceIdentity{Handle: "f-2049-1001", Generation: "f-2049-1001"}
	rebindNew  = SourceIdentity{Handle: "f-2065-7001", Generation: "f-2065-7001"}
	rebindOld2 = SourceIdentity{Handle: "f-2049-900", Generation: "f-2049-900"}
)

// rebindFixture is a database with:
//   - session 1, local: source ” named rebindOld with proofs of reads 1
//     and 3, a historical read 4 without a proof, an earlier read 6 proven
//     against an older file, and a followed file's read 2 and an
//     attribution entry 5 that belong to other paths;
//   - session 2, local: a sentinel whose source carries the same name;
//   - session 3, on a worker machine;
//   - one event.
func rebindFixture(t *testing.T) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	root := newRoot(t)
	s := openStore(t, root)
	if err := s.SyncMachines(ctx, []MachineBinding{{Key: "build", SSH: "fixture", Root: "/fixture"}}); err != nil {
		t.Fatal(err)
	}
	o, p := rebindOld, rebindOld2
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','one','owner','idle',1,1)`,
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(2,'s','two','owner','idle',1,1)`,
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,machine) VALUES(3,'s','three','owner','idle',1,1,'build')`,
		`INSERT INTO sessions(id,thread_id,agent,state,log_offset,created_at,updated_at) VALUES(1,1,'fake','idle',300,1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,log_offset,created_at,updated_at) VALUES(2,2,'fake','idle',50,1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,log_offset,created_at,updated_at) VALUES(3,3,'fake','idle',50,1,1)`,
		fmt.Sprintf(`INSERT INTO session_io_sources(session_id,path,handle,generation) VALUES
			(1,'','%s','%s'),(1,'notes.jsonl','f-2049-1002','f-2049-1002'),(2,'','%[1]s','%[2]s'),(3,'','%[1]s','%[2]s')`, o.Handle, o.Generation),
		`INSERT INTO session_reads(session_id,n,path,start,end) VALUES
			(1,1,'',0,100),(1,2,'notes.jsonl',0,40),(1,3,'',100,250),(1,4,'',250,300),(1,5,'@attr:e30',-1,-1),(1,6,'',0,10),
			(2,1,'',0,50),(3,1,'',0,50)`,
		fmt.Sprintf(`INSERT INTO session_read_proofs(session_id,n,digest,handle,generation) VALUES
			(1,1,'d1','%[1]s','%[2]s'),(1,2,'d2','f-2049-1002','f-2049-1002'),(1,3,'d3','%[1]s','%[2]s'),(1,6,'d6','%[3]s','%[4]s'),
			(2,1,'s1','%[1]s','%[2]s'),(3,1,'r1','%[1]s','%[2]s')`, o.Handle, o.Generation, p.Handle, p.Generation),
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	appendEvents(t, s, "s", 1)
	return s, root
}

// rebindReads is session 1's complete expected read/proof set for path ”.
func rebindReads() []RetainedRead {
	return []RetainedRead{
		{N: 1, Start: 0, End: 100, Proof: &RetainedProof{Digest: "d1", Source: rebindOld}},
		{N: 3, Start: 100, End: 250, Proof: &RetainedProof{Digest: "d3", Source: rebindOld}},
		{N: 4, Start: 250, End: 300},
		{N: 6, Start: 0, End: 10, Proof: &RetainedProof{Digest: "d6", Source: rebindOld2}},
	}
}

func rebindRequest() SourceRebind {
	return SourceRebind{Session: 1, Path: "", Old: rebindOld, Reads: rebindReads(), New: rebindNew}
}

func rebind(s *Store, r SourceRebind) error {
	return s.Update(context.Background(), func(tx *Tx) error { return tx.RebindSessionSource(context.Background(), r) })
}

// rebindSnapshot is every row the rebind could touch or must leave alone.
func rebindSnapshot(t *testing.T, s *Store) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'source', session_id, path, handle, generation FROM session_io_sources ORDER BY session_id, path`,
		`SELECT 'read', session_id, n, path, start, end FROM session_reads ORDER BY session_id, n`,
		`SELECT 'proof', session_id, n, digest, handle, generation FROM session_read_proofs ORDER BY session_id, n`,
		`SELECT 'session', id, state, log_offset FROM sessions ORDER BY id`,
		`SELECT 'event', pos, kind, data FROM events ORDER BY pos`,
	} {
		rows, err := s.DB.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			var parts []string
			for _, v := range vals {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				parts = append(parts, fmt.Sprint(v))
			}
			out = append(out, strings.Join(parts, "|"))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return out
}

func reopen(t *testing.T, s *Store, root string) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return openStore(t, root)
}

func TestRebindSessionSourceMovesSourceAndItsProofsTogether(t *testing.T) {
	s, root := rebindFixture(t)
	before := rebindSnapshot(t, s)
	if err := rebind(s, rebindRequest()); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, root)
	o, n := rebindOld.Handle+"|"+rebindOld.Generation, rebindNew.Handle+"|"+rebindNew.Generation
	want := slices.Clone(before)
	for i, row := range want {
		switch row {
		case "source|1||" + o:
			want[i] = "source|1||" + n
		case "proof|1|1|d1|" + o:
			want[i] = "proof|1|1|d1|" + n
		case "proof|1|3|d3|" + o:
			want[i] = "proof|1|3|d3|" + n
		}
	}
	if got := rebindSnapshot(t, s); !slices.Equal(got, want) {
		t.Fatalf("after rebind:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The same request again names an identity no longer stored, and a
	// request back to the old name from stale facts cannot undo the newer one.
	after := rebindSnapshot(t, s)
	back := rebindRequest()
	back.New = rebindOld2
	for _, r := range []SourceRebind{rebindRequest(), back} {
		if err := rebind(s, r); !errors.Is(err, ErrSourceRebindRefused) {
			t.Fatalf("repeated request: %v, want refusal", err)
		}
	}
	if got := rebindSnapshot(t, s); !slices.Equal(got, after) {
		t.Fatalf("repeated request changed rows:\n%s", strings.Join(got, "\n"))
	}
}

func TestRebindSessionSourceRefusesUnexpectedFacts(t *testing.T) {
	for name, change := range map[string]func(r *SourceRebind){
		"stale generation":     func(r *SourceRebind) { r.Old.Generation = "f-2049-1000" },
		"stale handle":         func(r *SourceRebind) { r.Old.Handle = "f-2049-1000" },
		"missing proof row":    func(r *SourceRebind) { r.Reads = slices.Delete(r.Reads, 1, 2) },
		"missing unproven row": func(r *SourceRebind) { r.Reads = slices.Delete(r.Reads, 2, 3) },
		"extra row":            func(r *SourceRebind) { r.Reads = append(r.Reads, RetainedRead{N: 7, Start: 300, End: 310}) },
		"other path's row": func(r *SourceRebind) {
			r.Reads = append(r.Reads, RetainedRead{N: 2, Start: 0, End: 40, Proof: &RetainedProof{Digest: "d2", Source: SourceIdentity{"f-2049-1002", "f-2049-1002"}}})
		},
		"duplicate row":          func(r *SourceRebind) { r.Reads = append(r.Reads, r.Reads[0]) },
		"changed digest":         func(r *SourceRebind) { r.Reads[0].Proof.Digest = "dx" },
		"changed start":          func(r *SourceRebind) { r.Reads[1].Start = 101 },
		"changed end":            func(r *SourceRebind) { r.Reads[1].End = 249 },
		"changed n":              func(r *SourceRebind) { r.Reads[2].N = 7 },
		"proof not stored":       func(r *SourceRebind) { r.Reads[2].Proof = &RetainedProof{Digest: "d4", Source: rebindOld} },
		"proof expected absent":  func(r *SourceRebind) { r.Reads[0].Proof = nil },
		"changed proof identity": func(r *SourceRebind) { r.Reads[3].Proof.Source = rebindOld },
		"no reads":               func(r *SourceRebind) { r.Reads = nil },
		"wrong session":          func(r *SourceRebind) { r.Session = 99 },
		"other session":          func(r *SourceRebind) { r.Session = 2 },
		"wrong path":             func(r *SourceRebind) { r.Path = "notes.jsonl" },
		"unknown path":           func(r *SourceRebind) { r.Path = "missing" },
		"remote session": func(r *SourceRebind) {
			r.Session = 3
			r.Reads = []RetainedRead{{N: 1, Start: 0, End: 50, Proof: &RetainedProof{Digest: "r1", Source: rebindOld}}}
		},
		"no replacement":   func(r *SourceRebind) { r.New = SourceIdentity{} },
		"same identity":    func(r *SourceRebind) { r.New = r.Old },
		"half replacement": func(r *SourceRebind) { r.New.Generation = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s, root := rebindFixture(t)
			before := rebindSnapshot(t, s)
			r := rebindRequest()
			change(&r)
			if err := rebind(s, r); !errors.Is(err, ErrSourceRebindRefused) {
				t.Fatalf("got %v, want refusal", err)
			}
			s = reopen(t, s, root)
			if got := rebindSnapshot(t, s); !slices.Equal(got, before) {
				t.Fatalf("refused rebind changed rows:\n%s", strings.Join(got, "\n"))
			}
		})
	}
}

// A write that fails part way leaves both tables as they were, whether
// the caller rolls its transaction back or commits it anyway.
func TestRebindSessionSourceRollsBackInjectedFailure(t *testing.T) {
	for _, table := range []string{"session_io_sources", "session_read_proofs"} {
		for _, commit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s commit=%v", table, commit), func(t *testing.T) {
				s, root := rebindFixture(t)
				before := rebindSnapshot(t, s)
				if _, err := s.DB.Exec(`CREATE TRIGGER injected_failure BEFORE UPDATE ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
					t.Fatal(err)
				}
				var rebindErr error
				err := s.Update(context.Background(), func(tx *Tx) error {
					rebindErr = tx.RebindSessionSource(context.Background(), rebindRequest())
					if commit {
						return nil
					}
					return rebindErr
				})
				if rebindErr == nil || !strings.Contains(rebindErr.Error(), "injected failure") {
					t.Fatalf("rebind: %v, want the injected failure", rebindErr)
				}
				if errors.Is(rebindErr, ErrSourceRebindRefused) {
					t.Fatalf("a failed write is reported as a refusal: %v", rebindErr)
				}
				if commit != (err == nil) {
					t.Fatalf("update: %v", err)
				}
				if _, err := s.DB.Exec(`DROP TRIGGER injected_failure`); err != nil {
					t.Fatal(err)
				}
				s = reopen(t, s, root)
				if got := rebindSnapshot(t, s); !slices.Equal(got, before) {
					t.Fatalf("failed rebind left a partial update:\n%s", strings.Join(got, "\n"))
				}
				// Nothing was half done: the same request still applies.
				if err := rebind(s, rebindRequest()); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// Two proposals made from the same stale facts, through separate
// connections, cannot both commit different replacements.
func TestRebindSessionSourceConcurrentProposalsCommitOne(t *testing.T) {
	s, root := rebindFixture(t)
	other := openStore(t, root)
	news := []SourceIdentity{rebindNew, {Handle: "f-2081-7001", Generation: "f-2081-7001"}}
	errs := make([]error, len(news))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, st := range []*Store{s, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rebindRequest()
			r.New = news[i]
			<-start
			errs[i] = rebind(st, r)
		}()
	}
	close(start)
	wg.Wait()
	won := -1
	for i, err := range errs {
		switch {
		case err == nil && won < 0:
			won = i
		case err == nil:
			t.Fatalf("both proposals committed")
		case !errors.Is(err, ErrSourceRebindRefused):
			t.Fatalf("proposal %d: %v", i, err)
		}
	}
	if won < 0 {
		t.Fatalf("neither proposal committed: %v", errs)
	}
	other.Close()
	s = reopen(t, s, root)
	w := news[won]
	rows, err := s.DB.Query(`SELECT 'source', handle, generation FROM session_io_sources WHERE session_id=1 AND path=''
		UNION ALL SELECT 'proof', handle, generation FROM session_read_proofs WHERE session_id=1 AND n IN (1,3)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var got SourceIdentity
		if err := rows.Scan(&kind, &got.Handle, &got.Generation); err != nil {
			t.Fatal(err)
		}
		if got != w {
			t.Fatalf("%s names %+v, want the winner %+v", kind, got, w)
		}
	}
}

// A ctx that ends between the source and proof updates still lets the
// partial rebind be undone, so the caller cannot commit half of it.
func TestRebindSessionSourceUndoIgnoresEndedContext(t *testing.T) {
	s, root := rebindFixture(t)
	before := rebindSnapshot(t, s)
	ended, cancel := context.WithCancel(context.Background())
	err := s.Update(context.Background(), func(tx *Tx) error {
		if _, err := tx.Exec(`SAVEPOINT session_source_rebind`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE session_io_sources SET handle=?, generation=? WHERE session_id=1 AND path=''`, rebindNew.Handle, rebindNew.Generation); err != nil {
			return err
		}
		cancel()
		if err := tx.undoRebind(ended); err != nil {
			t.Errorf("undo: %v", err)
		}
		return nil // the caller commits anyway
	})
	if err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, root)
	if got := rebindSnapshot(t, s); !slices.Equal(got, before) {
		t.Fatalf("undo with an ended ctx kept a partial rebind:\n%s", strings.Join(got, "\n"))
	}
}
