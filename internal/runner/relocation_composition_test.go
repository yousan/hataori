package runner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/store"
)

// These tests compose two merged primitives at the byte/storage seam: a local
// session's events file is copied to a new inode, machineio.Local.VerifyRelocated
// proves the copy still holds the consumed bytes, store.Tx.RebindSessionSource
// moves the stored identity and its proofs, and machineio.Local.Read resumes at
// the stored offset. They do not exercise the runner's lifecycle (warmIO, the
// owned resume path or source pinning): those remain the parent's integration.
//
// The stored rows are normalized facts written by the test, not rows the
// runner produced, and the events file holds arbitrary bytes, not agent
// output: the seam under test is a byte stream, so nothing here parses it.

// Session 1 is the session under test; session 2 is an unrelated local
// session whose source happens to carry the same identity.
const (
	relocSession   = 1
	relocUnrelated = 2
	relocFollowed  = "followed.jsonl"
	// relocCut1 and relocConsumed split what session 1 consumed into two
	// proven reads. Both are off any MaxRead boundary and the first range
	// spans one, so verification and reads cross chunk edges.
	relocCut1     = machineio.MaxRead + 4321
	relocConsumed = relocCut1 + 29_999
	relocSize     = relocConsumed + 2*machineio.MaxRead + 777
	// relocReadLimit is deliberately small and odd so resuming takes many
	// Local.Read calls whose edges match neither cut.
	relocReadLimit = 4093
)

// Named assertions. The happy path must pass all of them; each negative
// control must fail the one it names.
var (
	errSuffixNotOnce  = errors.New("assertion suffix-exactly-once failed")
	errProofNotMoved  = errors.New("assertion proofs-follow-source failed")
	errRowsChanged    = errors.New("assertion only-identity-moved failed")
	errProofUnproven  = errors.New("assertion stored-proofs-hold failed")
	errSourceNotFound = errors.New("assertion stored-source-present failed")
)

// relocBytes returns n arbitrary but reproducible bytes (SHA-256 in counter
// mode). They contain zero bytes, newlines and invalid UTF-8 at random
// places, so nothing can depend on line or message structure.
func relocBytes(n int) []byte {
	out := make([]byte, 0, n+sha256.Size)
	var ctr [8]byte
	for i := uint64(0); len(out) < n; i++ {
		binary.BigEndian.PutUint64(ctr[:], i)
		h := sha256.Sum256(append([]byte("hataori relocation composition fixture "), ctr[:]...))
		out = append(out, h[:]...)
	}
	return out[:n]
}

// relocDigest is calculated here, independently of the runner's and
// machineio's digest helpers.
func relocDigest(b []byte) string {
	h := sha256.New()
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

type relocFixture struct {
	t        *testing.T
	ctx      context.Context
	root     string
	st       *store.Store
	l        *machineio.Local
	events   string
	original string // the pre-copy inode, kept alive so the copy cannot reuse it
	data     []byte
	old      store.SourceIdentity
	followed store.SourceIdentity
}

// newRelocFixture writes the events file, takes its identity through
// Local.Source and persists session 1's consumed offset, reads and proofs.
func newRelocFixture(t *testing.T) *relocFixture {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	dir := StateDir(root, relocSession)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f := &relocFixture{t: t, ctx: context.Background(), root: root, l: &machineio.Local{Dir: dir},
		events: filepath.Join(dir, host.EventsFile), original: filepath.Join(dir, "events.before-copy"),
		data: relocBytes(relocSize)}
	if err := os.WriteFile(f.events, f.data, 0600); err != nil {
		t.Fatal(err)
	}
	src, err := f.l.Source(f.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	f.old = store.SourceIdentity{Handle: src.Handle, Generation: src.Generation}
	f.followed = store.SourceIdentity{Handle: "f-followed", Generation: "f-followed"}
	f.st = openStore(t, root)

	o, w := f.old, f.followed
	d1, d2 := relocDigest(f.data[:relocCut1]), relocDigest(f.data[relocCut1:relocConsumed])
	f.exec(
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','one','owner','idle',1,1),(2,'s','two','owner','idle',1,1)`,
		fmt.Sprintf(`INSERT INTO sessions(id,thread_id,agent,state,log_offset,created_at,updated_at) VALUES(1,1,'fake','idle',%d,1,1),(2,2,'fake','idle',%d,1,1)`, relocConsumed, relocCut1),
		fmt.Sprintf(`INSERT INTO session_io_sources(session_id,path,handle,generation) VALUES
			(1,'','%s','%s'),(1,'%s','%s','%s'),(2,'','%[1]s','%[2]s')`, o.Handle, o.Generation, relocFollowed, w.Handle, w.Generation),
		fmt.Sprintf(`INSERT INTO session_reads(session_id,n,path,start,end) VALUES
			(1,1,'',0,%d),(1,2,'%s',0,17),(1,3,'',%[1]d,%[3]d),(2,1,'',0,%[1]d)`, relocCut1, relocFollowed, relocConsumed),
		fmt.Sprintf(`INSERT INTO session_read_proofs(session_id,n,digest,handle,generation) VALUES
			(1,1,'%s','%s','%s'),(1,2,'%s','%s','%s'),(1,3,'%s','%[2]s','%[3]s'),(2,1,'%[1]s','%[2]s','%[3]s')`,
			d1, o.Handle, o.Generation, relocDigest([]byte("followed fixture")), w.Handle, w.Generation, d2),
	)
	return f
}

func (f *relocFixture) exec(qs ...string) {
	f.t.Helper()
	for _, q := range qs {
		if _, err := f.st.DB.Exec(q); err != nil {
			f.t.Fatalf("%s: %v", q, err)
		}
	}
}

// copyEvents replaces the events file with a new inode holding b, the way a
// stopped root is copied to another filesystem.
func (f *relocFixture) copyEvents(b []byte) {
	f.t.Helper()
	if err := os.Rename(f.events, f.original); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.events, b, 0600); err != nil {
		f.t.Fatal(err)
	}
	src, err := f.l.Source(f.ctx, "")
	if err != nil {
		f.t.Fatal(err)
	}
	if src.Generation == f.old.Generation {
		f.t.Fatalf("copy kept the identity %s", src.Generation)
	}
}

func (f *relocFixture) reopen() {
	f.t.Helper()
	if err := f.st.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.st = openStore(f.t, f.root)
}

// relocFacts is what a caller retained from the store before the copy.
type relocFacts struct {
	old    store.SourceIdentity
	reads  []store.RetainedRead
	offset int64
}

func (f *relocFixture) retained() relocFacts {
	f.t.Helper()
	var r relocFacts
	if err := f.st.DB.QueryRow(`SELECT handle, generation FROM session_io_sources WHERE session_id=? AND path=''`, relocSession).
		Scan(&r.old.Handle, &r.old.Generation); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=?`, relocSession).Scan(&r.offset); err != nil {
		f.t.Fatal(err)
	}
	rows, err := f.st.DB.Query(`SELECT r.n, r.start, r.end, p.digest, p.handle, p.generation
		FROM session_reads r LEFT JOIN session_read_proofs p ON p.session_id=r.session_id AND p.n=r.n
		WHERE r.session_id=? AND r.path='' ORDER BY r.n`, relocSession)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var rd store.RetainedRead
		var digest, handle, generation *string
		if err := rows.Scan(&rd.N, &rd.Start, &rd.End, &digest, &handle, &generation); err != nil {
			f.t.Fatal(err)
		}
		if digest != nil {
			rd.Proof = &store.RetainedProof{Digest: *digest, Source: store.SourceIdentity{Handle: *handle, Generation: *generation}}
		}
		r.reads = append(r.reads, rd)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return r
}

// evidence is the retained ranges proven against the old identity, in
// file order.
func (r relocFacts) evidence() machineio.RelocationEvidence {
	ev := machineio.RelocationEvidence{Old: machineio.Source{Handle: r.old.Handle, Generation: r.old.Generation}}
	for _, rd := range r.reads {
		if rd.Proof != nil && rd.Proof.Source == r.old {
			ev.Ranges = append(ev.Ranges, machineio.RetainedRange{Start: rd.Start, End: rd.End, Digest: rd.Proof.Digest})
		}
	}
	slices.SortFunc(ev.Ranges, func(a, b machineio.RetainedRange) int { return cmp.Compare(a.Start, b.Start) })
	return ev
}

func (r relocFacts) request(verified machineio.Source) store.SourceRebind {
	return store.SourceRebind{Session: relocSession, Path: "", Old: r.old, Reads: r.reads,
		New: store.SourceIdentity{Handle: verified.Handle, Generation: verified.Generation}}
}

// rebindStep is how a run moves the stored identity. The real one is the
// merged store API; a negative control substitutes a broken one.
type rebindStep func(ctx context.Context, tx *store.Tx, r store.SourceRebind) error

func storeRebind(ctx context.Context, tx *store.Tx, r store.SourceRebind) error {
	return tx.RebindSessionSource(ctx, r)
}

// resumeStep picks the offset a run resumes reading at, given the stored one.
type resumeStep func(stored int64) int64

func storedOffset(stored int64) int64 { return stored }

// relocRun is what one composition observed.
type relocRun struct {
	verified      machineio.Source
	before, after []string
	resumed       []byte
	source        machineio.Source
}

// run verifies the copy, rebinds from the exact retained facts, reopens the
// store and resumes reading through Local.Read.
func (f *relocFixture) run(facts relocFacts, rebind rebindStep, resume resumeStep) relocRun {
	f.t.Helper()
	var out relocRun
	out.before = f.snapshot()
	src, err := f.l.VerifyRelocated(f.ctx, facts.evidence())
	if err != nil {
		f.t.Fatalf("verify copy: %v", err)
	}
	out.verified = src
	if err := f.st.Update(f.ctx, func(tx *store.Tx) error { return rebind(f.ctx, tx, facts.request(src)) }); err != nil {
		f.t.Fatalf("rebind: %v", err)
	}
	f.reopen()
	out.after = f.snapshot()
	var offset int64
	out.source, offset = f.stored()
	out.resumed, err = f.readFrom(out.source, resume(offset))
	if err != nil {
		f.t.Fatalf("resume read: %v", err)
	}
	return out
}

// stored is session 1's events source and consumed offset as the store now
// holds them.
func (f *relocFixture) stored() (machineio.Source, int64) {
	f.t.Helper()
	var s machineio.Source
	var off int64
	if err := f.st.DB.QueryRow(`SELECT handle, generation FROM session_io_sources WHERE session_id=? AND path=''`, relocSession).
		Scan(&s.Handle, &s.Generation); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.DB.QueryRow(`SELECT log_offset FROM sessions WHERE id=?`, relocSession).Scan(&off); err != nil {
		f.t.Fatal(err)
	}
	return s, off
}

// readFrom reads src from off to its end in relocReadLimit pieces.
func (f *relocFixture) readFrom(src machineio.Source, off int64) ([]byte, error) {
	var out []byte
	for {
		r, err := f.l.Read(f.ctx, src, off, relocReadLimit)
		if err != nil {
			return out, err
		}
		if r.Offset != off {
			return out, fmt.Errorf("read at %d answered for %d", off, r.Offset)
		}
		if len(r.Data) == 0 {
			return out, nil
		}
		out = append(out, r.Data...)
		off += int64(len(r.Data))
	}
}

// snapshot is every row the composition could touch or must leave alone.
func (f *relocFixture) snapshot() []string {
	f.t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'source', session_id, path, handle, generation FROM session_io_sources ORDER BY session_id, path`,
		`SELECT 'read', session_id, n, path, start, end FROM session_reads ORDER BY session_id, n`,
		`SELECT 'proof', session_id, n, digest, handle, generation FROM session_read_proofs ORDER BY session_id, n`,
		`SELECT 'session', id, state, log_offset FROM sessions ORDER BY id`,
	} {
		rows, err := f.st.DB.Query(q)
		if err != nil {
			f.t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				f.t.Fatal(err)
			}
			parts := make([]string, len(vals))
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				parts[i] = fmt.Sprint(v)
			}
			out = append(out, strings.Join(parts, "|"))
		}
		if err := rows.Err(); err != nil {
			f.t.Fatal(err)
		}
		rows.Close()
	}
	return out
}

// checkSuffixOnce: the resumed bytes are exactly the unread suffix, so no
// consumed byte comes back and no unread byte is skipped.
func (f *relocFixture) checkSuffixOnce(got []byte) error {
	want := f.data[relocConsumed:]
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%w: resumed %d bytes (digest %s), want the %d-byte suffix (digest %s)",
			errSuffixNotOnce, len(got), relocDigest(got), len(want), relocDigest(want))
	}
	return nil
}

// checkRebound: the only change is session 1's events source and every
// proof of it moving from old to new; reads, offsets, digests, order, the
// followed file and session 2 are as they were.
func (f *relocFixture) checkRebound(before, after []string, newID store.SourceIdentity) error {
	oldPair := f.old.Handle + "|" + f.old.Generation
	newPair := newID.Handle + "|" + newID.Generation
	want := make([]string, len(before))
	for i, row := range before {
		if strings.HasPrefix(row, fmt.Sprintf("source|%d||", relocSession)) || strings.HasPrefix(row, fmt.Sprintf("proof|%d|", relocSession)) {
			row = strings.Replace(row, oldPair, newPair, 1)
		}
		want[i] = row
	}
	if slices.Equal(after, want) {
		return nil
	}
	for _, row := range after {
		if strings.HasPrefix(row, fmt.Sprintf("proof|%d|", relocSession)) && strings.HasSuffix(row, oldPair) {
			return fmt.Errorf("%w: %s still names the old identity", errProofNotMoved, row)
		}
	}
	return fmt.Errorf("%w:\n got %q\nwant %q", errRowsChanged, after, want)
}

// checkProofsHold: every stored proof of session 1's events source reads
// back, through Local.Read under the identity it names, to its digest and
// to the digest calculated from the fixture.
func (f *relocFixture) checkProofsHold() error {
	rows, err := f.st.DB.Query(`SELECT r.n, r.start, r.end, p.digest, p.handle, p.generation
		FROM session_reads r JOIN session_read_proofs p ON p.session_id=r.session_id AND p.n=r.n
		WHERE r.session_id=? AND r.path='' ORDER BY r.n`, relocSession)
	if err != nil {
		return err
	}
	defer rows.Close()
	proven := 0
	for rows.Next() {
		var n, start, end int64
		var digest string
		var src machineio.Source
		if err := rows.Scan(&n, &start, &end, &digest, &src.Handle, &src.Generation); err != nil {
			return err
		}
		b, err := f.readRange(src, start, end)
		if err != nil {
			return fmt.Errorf("%w: read %d [%d,%d) under %s: %v", errProofUnproven, n, start, end, src.Generation, err)
		}
		if got := relocDigest(b); got != digest || got != relocDigest(f.data[start:end]) {
			return fmt.Errorf("%w: read %d [%d,%d) digests to %s, stored %s", errProofUnproven, n, start, end, got, digest)
		}
		proven++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if proven == 0 {
		return fmt.Errorf("%w: no stored proof", errProofUnproven)
	}
	return nil
}

func (f *relocFixture) readRange(src machineio.Source, start, end int64) ([]byte, error) {
	var out []byte
	for off := start; off < end; {
		r, err := f.l.Read(f.ctx, src, off, int(min(int64(relocReadLimit), end-off)))
		if err != nil {
			return out, err
		}
		if len(r.Data) == 0 {
			return out, &machineio.ReadError{State: "truncated"}
		}
		out = append(out, r.Data...)
		off += int64(len(r.Data))
	}
	return out, nil
}

// checkSourceVerified: the store names exactly the identity verification
// observed, which is the file now at the events path.
func (f *relocFixture) checkSourceVerified(stored, verified machineio.Source) error {
	now, err := f.l.Source(f.ctx, "")
	if err != nil {
		return fmt.Errorf("%w: %v", errSourceNotFound, err)
	}
	if stored != verified || stored.Generation != now.Generation {
		return fmt.Errorf("%w: stored %+v, verified %+v, file %+v", errSourceNotFound, stored, verified, now)
	}
	return nil
}

// assertions runs every named assertion of a composition.
func (f *relocFixture) assertions(r relocRun) error {
	newID := store.SourceIdentity{Handle: r.verified.Handle, Generation: r.verified.Generation}
	return errors.Join(
		f.checkSuffixOnce(r.resumed),
		f.checkRebound(r.before, r.after, newID),
		f.checkProofsHold(),
		f.checkSourceVerified(r.source, r.verified),
	)
}

func wantReadState(t *testing.T, err error, state string) {
	t.Helper()
	var re *machineio.ReadError
	if !errors.As(err, &re) || re.State != state {
		t.Fatalf("want read state %q, got %v", state, err)
	}
}

func TestRelocationCompositionResumesUnreadSuffixOnce(t *testing.T) {
	f := newRelocFixture(t)
	facts := f.retained()
	if facts.offset != relocConsumed || len(facts.reads) != 2 {
		t.Fatalf("retained facts %+v", facts)
	}
	f.copyEvents(f.data)
	r := f.run(facts, storeRebind, storedOffset)
	if err := f.assertions(r); err != nil {
		t.Fatal(err)
	}
	// Reading on from the end gives nothing more: the suffix came once.
	if more, err := f.readFrom(r.source, relocSize); err != nil || len(more) != 0 {
		t.Fatalf("read past the suffix: %d bytes, %v", len(more), err)
	}
	// The pre-copy file was only read.
	if b, err := os.ReadFile(f.original); err != nil || !bytes.Equal(b, f.data) {
		t.Fatalf("original changed: %v", err)
	}
}

// A copy whose retained bytes differ, or that lost some, yields no identity
// to rebind to, and the store keeps naming the old file, which Local.Read
// refuses rather than reading the copy.
func TestRelocationCompositionRefusesChangedOrTruncatedCopy(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		copy        func([]byte) []byte
	}{
		{"changed first range", "changed", func(b []byte) []byte { b[relocCut1-1] ^= 0x01; return b }},
		{"changed second range", "changed", func(b []byte) []byte { b[relocCut1] ^= 0x80; return b }},
		{"truncated inside consumed", "truncated", func(b []byte) []byte { return b[:relocConsumed-1] }},
		{"truncated to nothing", "truncated", func(b []byte) []byte { return b[:0] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelocFixture(t)
			facts := f.retained()
			f.copyEvents(tc.copy(slices.Clone(f.data)))
			before := f.snapshot()
			src, err := f.l.VerifyRelocated(f.ctx, facts.evidence())
			wantReadState(t, err, tc.state)
			if src != (machineio.Source{}) {
				t.Fatalf("refused verification returned identity %+v", src)
			}
			// Without a verified identity there is nothing to commit.
			err = f.st.Update(f.ctx, func(tx *store.Tx) error { return tx.RebindSessionSource(f.ctx, facts.request(src)) })
			if !errors.Is(err, store.ErrSourceRebindRefused) {
				t.Fatalf("rebind to no identity: %v", err)
			}
			f.reopen()
			if after := f.snapshot(); !slices.Equal(after, before) {
				t.Fatalf("store changed:\n got %q\nwant %q", after, before)
			}
			stored, off := f.stored()
			_, err = f.l.Read(f.ctx, stored, off, relocReadLimit)
			wantReadState(t, err, "replaced")
		})
	}
}

// A copy that still holds the retained bytes is no licence to rebind from
// facts the store no longer holds: when a read or proof changed after the
// caller retained them, the rebind is refused and nothing moves.
func TestRelocationCompositionRefusesStaleRetainedFacts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stale func(f *relocFixture) []string
	}{
		{"read appended", func(f *relocFixture) []string {
			return []string{
				fmt.Sprintf(`INSERT INTO session_reads(session_id,n,path,start,end) VALUES(1,4,'',%d,%d)`, relocConsumed, relocConsumed+10),
				fmt.Sprintf(`INSERT INTO session_read_proofs(session_id,n,digest,handle,generation) VALUES(1,4,'%s','%s','%s')`,
					relocDigest(f.data[relocConsumed:relocConsumed+10]), f.old.Handle, f.old.Generation),
				fmt.Sprintf(`UPDATE sessions SET log_offset=%d WHERE id=1`, relocConsumed+10),
			}
		}},
		{"proof digest changed", func(f *relocFixture) []string {
			return []string{fmt.Sprintf(`UPDATE session_read_proofs SET digest='%s' WHERE session_id=1 AND n=3`, relocDigest([]byte("other")))}
		}},
		{"proof dropped", func(f *relocFixture) []string {
			return []string{`DELETE FROM session_read_proofs WHERE session_id=1 AND n=1`}
		}},
		{"source already moved", func(f *relocFixture) []string {
			return []string{`UPDATE session_io_sources SET handle='f-elsewhere', generation='f-elsewhere' WHERE session_id=1 AND path=''`}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelocFixture(t)
			facts := f.retained()
			f.copyEvents(f.data)
			src, err := f.l.VerifyRelocated(f.ctx, facts.evidence())
			if err != nil {
				t.Fatalf("verify copy: %v", err)
			}
			f.exec(tc.stale(f)...)
			before := f.snapshot()
			err = f.st.Update(f.ctx, func(tx *store.Tx) error { return tx.RebindSessionSource(f.ctx, facts.request(src)) })
			if !errors.Is(err, store.ErrSourceRebindRefused) {
				t.Fatalf("stale rebind: %v", err)
			}
			f.reopen()
			if after := f.snapshot(); !slices.Equal(after, before) {
				t.Fatalf("store changed:\n got %q\nwant %q", after, before)
			}
			stored, _ := f.stored()
			if stored.Generation == src.Generation {
				t.Fatalf("store names the verified copy %s", src.Generation)
			}
		})
	}
}

// Verification observes a file; it does not pin it. When the candidate is
// replaced after it was verified, the rebind still commits the identity it
// was given, and the ordinary Local.Read generation check is what refuses
// the replacement. This shows detection only: a verified identity is not
// permission to adopt whatever is at the path later.
func TestRelocationCompositionDetectsReplacementAfterVerification(t *testing.T) {
	f := newRelocFixture(t)
	facts := f.retained()
	f.copyEvents(f.data)
	src, err := f.l.VerifyRelocated(f.ctx, facts.evidence())
	if err != nil {
		t.Fatalf("verify copy: %v", err)
	}
	// Same bytes, new inode; the verified one is kept so it cannot be reused.
	if err := os.Rename(f.events, filepath.Join(filepath.Dir(f.events), "events.verified")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.events, f.data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Update(f.ctx, func(tx *store.Tx) error { return tx.RebindSessionSource(f.ctx, facts.request(src)) }); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	f.reopen()
	stored, off := f.stored()
	if stored.Generation != src.Generation {
		t.Fatalf("stored %+v, verified %+v", stored, src)
	}
	got, err := f.readFrom(stored, off)
	wantReadState(t, err, "replaced")
	if len(got) != 0 {
		t.Fatalf("read %d bytes of the replacement", len(got))
	}
	if err := f.checkSourceVerified(stored, src); !errors.Is(err, errSourceNotFound) {
		t.Fatalf("stored-source-present passed for a replaced file: %v", err)
	}
}

// Negative controls: the same composition with one step broken must fail the
// named assertion that guards that step, so the happy path's passing is not
// vacuous.
func TestRelocationCompositionNegativeControls(t *testing.T) {
	t.Run("discard saved offset", func(t *testing.T) {
		f := newRelocFixture(t)
		facts := f.retained()
		f.copyEvents(f.data)
		r := f.run(facts, storeRebind, func(int64) int64 { return 0 })
		err := f.assertions(r)
		if !errors.Is(err, errSuffixNotOnce) {
			t.Fatalf("resuming from 0 passed suffix-exactly-once: %v", err)
		}
		for _, other := range []error{errProofNotMoved, errRowsChanged, errProofUnproven, errSourceNotFound} {
			if errors.Is(err, other) {
				t.Fatalf("control failed an unrelated assertion: %v", err)
			}
		}
	})
	t.Run("omit matching proof update", func(t *testing.T) {
		f := newRelocFixture(t)
		facts := f.retained()
		f.copyEvents(f.data)
		sourceOnly := func(ctx context.Context, tx *store.Tx, r store.SourceRebind) error {
			_, err := tx.ExecContext(ctx, `UPDATE session_io_sources SET handle=?, generation=?
				WHERE session_id=? AND path=? AND handle=? AND generation=?`,
				r.New.Handle, r.New.Generation, r.Session, r.Path, r.Old.Handle, r.Old.Generation)
			return err
		}
		r := f.run(facts, sourceOnly, storedOffset)
		err := f.assertions(r)
		if !errors.Is(err, errProofNotMoved) || !errors.Is(err, errProofUnproven) {
			t.Fatalf("a source-only rebind passed proofs-follow-source or stored-proofs-hold: %v", err)
		}
		if errors.Is(err, errSuffixNotOnce) || errors.Is(err, errSourceNotFound) {
			t.Fatalf("control failed an unrelated assertion: %v", err)
		}
	})
}
