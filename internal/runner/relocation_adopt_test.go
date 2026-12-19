package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/store"
)

// These tests drive adoptRelocatedEvents over the relocation composition
// fixture (relocation_composition_test.go): session 1's events file, its
// consumed reads and proofs, and session 2 sharing the same identity.

func TestAdoptRelocatedEventsRebindsVerifiedCopy(t *testing.T) {
	f := newRelocFixture(t)
	f.copyEvents(f.data)
	before := f.snapshot()
	src, err := adoptRelocatedEvents(f.ctx, f.st, f.l, relocSession)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	f.reopen()
	stored, off := f.stored()
	resumed, err := f.readFrom(stored, off)
	if err != nil {
		t.Fatalf("resume read: %v", err)
	}
	newID := store.SourceIdentity{Handle: src.Handle, Generation: src.Generation}
	if err := errors.Join(
		f.checkRebound(before, f.snapshot(), newID),
		f.checkSuffixOnce(resumed),
		f.checkProofsHold(),
		f.checkSourceVerified(stored, src),
	); err != nil {
		t.Fatal(err)
	}
}

func TestAdoptRelocatedEventsRefuses(t *testing.T) {
	gapStart := int64(relocCut1 + 10)
	for _, tc := range []struct {
		name string
		// copy is the copied events file's content; nil copies it unchanged.
		copy   func(f *relocFixture) []byte
		noCopy bool
		// session is the session to adopt; zero means session 1.
		session int64
		setup   func(f *relocFixture)
		// replace runs inside the rebind transaction, before its commit.
		replace bool
		want    func(t *testing.T, err error)
	}{
		{name: "changed byte in a read range",
			copy: func(f *relocFixture) []byte {
				b := slices.Clone(f.data)
				b[relocCut1+5] ^= 0x01
				return b
			},
			want: func(t *testing.T, err error) { wantReadState(t, err, "changed") }},
		{name: "read without proof",
			// The unproven read is the last one and the offset ends where
			// the proven bytes do, so only the proof check can refuse.
			setup: func(f *relocFixture) {
				f.exec(`DELETE FROM session_read_proofs WHERE session_id=1 AND n=3`,
					fmt.Sprintf(`UPDATE sessions SET log_offset=%d WHERE id=1`, relocCut1))
			},
			want: wantErrorText("has no proof")},
		{name: "gap inside the proven ranges",
			// The digest matches the gapped range, so only the coverage
			// check can refuse.
			setup: func(f *relocFixture) {
				f.exec(fmt.Sprintf(`UPDATE session_reads SET start=%d WHERE session_id=1 AND n=3`, gapStart),
					fmt.Sprintf(`UPDATE session_read_proofs SET digest='%s' WHERE session_id=1 AND n=3`, relocDigest(f.data[gapStart:relocConsumed])))
			},
			want: wantErrorText("not contiguous")},
		{name: "read proven under another identity",
			// Only reads proven under the stored identity are evidence: the
			// first read is then a leading gap.
			setup: func(f *relocFixture) {
				f.exec(`UPDATE session_read_proofs SET handle='f-history', generation='f-history' WHERE session_id=1 AND n=1`)
			},
			want: wantErrorText("do not start at the beginning")},
		{name: "proven ranges miss the start",
			setup: func(f *relocFixture) {
				f.exec(`DELETE FROM session_read_proofs WHERE session_id=1 AND n=1`,
					`DELETE FROM session_reads WHERE session_id=1 AND n=1`)
			},
			want: wantErrorText("do not start at the beginning")},
		{name: "proven ranges end before the consumed offset",
			setup: func(f *relocFixture) {
				f.exec(fmt.Sprintf(`UPDATE sessions SET log_offset=%d WHERE id=1`, relocConsumed+10))
			},
			want: wantErrorText("before the consumed offset")},
		{name: "identity unchanged",
			noCopy: true,
			want:   func(t *testing.T, err error) { wantReadState(t, err, "not_relocated") }},
		{name: "session not local",
			// A placed thread cannot change machine, so session 3 is a
			// worker session holding session 1's source, reads and proofs.
			session: 3,
			setup: func(f *relocFixture) {
				f.exec(`INSERT INTO machines(key,ssh,root,configured) VALUES('worker','fixture','fixture',1)`,
					`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,machine) VALUES(3,'s','three','owner','idle',1,1,'worker')`,
					`INSERT INTO sessions(id,thread_id,agent,state,log_offset,created_at,updated_at) SELECT 3,3,agent,state,log_offset,created_at,updated_at FROM sessions WHERE id=1`,
					`INSERT INTO session_io_sources(session_id,path,handle,generation) SELECT 3,path,handle,generation FROM session_io_sources WHERE session_id=1`,
					`INSERT INTO session_reads(session_id,n,path,start,end) SELECT 3,n,path,start,end FROM session_reads WHERE session_id=1`,
					`INSERT INTO session_read_proofs(session_id,n,digest,handle,generation) SELECT 3,n,digest,handle,generation FROM session_read_proofs WHERE session_id=1`)
			},
			want: wantErrorText("session is not local")},
		{name: "file replaced before commit",
			replace: true,
			want:    func(t *testing.T, err error) { wantReadState(t, err, "replaced") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelocFixture(t)
			if !tc.noCopy {
				b := f.data
				if tc.copy != nil {
					b = tc.copy(f)
				}
				f.copyEvents(b)
			}
			if tc.setup != nil {
				tc.setup(f)
			}
			if tc.replace {
				beforeRelocationCommit = func() {
					// Same bytes, new inode; the verified one is kept so
					// the replacement cannot reuse its inode.
					if err := os.Rename(f.events, filepath.Join(filepath.Dir(f.events), "events.verified")); err != nil {
						t.Error(err)
					}
					if err := os.WriteFile(f.events, f.data, 0600); err != nil {
						t.Error(err)
					}
				}
				t.Cleanup(func() { beforeRelocationCommit = nil })
			}
			session := int64(relocSession)
			if tc.session != 0 {
				session = tc.session
			}
			before := f.snapshot()
			src, err := adoptRelocatedEvents(f.ctx, f.st, f.l, session)
			tc.want(t, err)
			if src != (machineio.Source{}) {
				t.Fatalf("refusal returned identity %+v", src)
			}
			f.reopen()
			if after := f.snapshot(); !slices.Equal(after, before) {
				t.Fatalf("store changed:\n got %q\nwant %q", after, before)
			}
		})
	}
}

func wantErrorText(text string) func(t *testing.T, err error) {
	return func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), text) {
			t.Fatalf("want an error containing %q, got %v", text, err)
		}
	}
}
