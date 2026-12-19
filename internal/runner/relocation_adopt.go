package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/store"
)

// beforeRelocationCommit lets tests replace the events file after
// verification, inside the rebind transaction.
var beforeRelocationCommit func()

// adoptRelocatedEvents moves a local session's stored events source to the
// file now at its events path, when that file is a copy holding every byte
// the session consumed under the stored identity. It verifies the copy
// against the store's snapshot, rebinds the source and its proofs in one
// transaction, and checks before committing that the path still names the
// verified file. On any refusal nothing is committed. It returns the adopted
// identity.
//
// The check before commit narrows, but does not close, the window in which
// the file can be replaced: Local.Read still refuses a later replacement by
// its generation.
func adoptRelocatedEvents(ctx context.Context, st *store.Store, l *machineio.Local, session int64) (machineio.Source, error) {
	snap, err := st.ReadSessionSource(ctx, session, "")
	if err != nil {
		return machineio.Source{}, err
	}
	ev, err := relocationEvidence(snap)
	if err != nil {
		return machineio.Source{}, err
	}
	verified, err := l.VerifyRelocated(ctx, ev)
	if err != nil {
		return machineio.Source{}, err
	}
	end := ev.Ranges[len(ev.Ranges)-1].End
	err = st.Update(ctx, func(tx *store.Tx) error {
		var offset int64
		if err := tx.QueryRowContext(ctx, `SELECT log_offset FROM sessions WHERE id=?`, session).Scan(&offset); err != nil {
			return fmt.Errorf("runner: adopt relocated events: %w", err)
		}
		if end < offset {
			return fmt.Errorf("runner: adopt relocated events: proven bytes end at %d, before the consumed offset %d", end, offset)
		}
		if err := tx.RebindSessionSource(ctx, store.SourceRebind{
			Session: session, Path: "", Old: snap.Source, Reads: snap.Reads,
			New: store.SourceIdentity{Handle: verified.Handle, Generation: verified.Generation},
		}); err != nil {
			return err
		}
		if beforeRelocationCommit != nil {
			beforeRelocationCommit()
		}
		now, err := l.Source(ctx, "")
		if err != nil {
			return err
		}
		if now.Handle != verified.Handle || now.Generation != verified.Generation {
			return &machineio.ReadError{State: "replaced"}
		}
		return nil
	})
	if err != nil {
		return machineio.Source{}, err
	}
	return verified, nil
}

// relocationEvidence builds the ranges to verify from the reads whose proof
// names the stored identity, in file order. Every read of the events path
// must have a proof: an unproven read holds bytes nothing can verify.
// Coverage gaps are left to VerifyRelocated, which refuses them.
func relocationEvidence(snap *store.SessionSourceSnapshot) (machineio.RelocationEvidence, error) {
	ev := machineio.RelocationEvidence{Old: machineio.Source{Handle: snap.Source.Handle, Generation: snap.Source.Generation}}
	for _, rd := range snap.Reads {
		if rd.Proof == nil {
			return ev, fmt.Errorf("runner: adopt relocated events: read %d [%d,%d) has no proof", rd.N, rd.Start, rd.End)
		}
		if rd.Proof.Source == snap.Source {
			ev.Ranges = append(ev.Ranges, machineio.RetainedRange{Start: rd.Start, End: rd.End, Digest: rd.Proof.Digest})
		}
	}
	if len(ev.Ranges) == 0 {
		return ev, errors.New("runner: adopt relocated events: no read is proven under the stored identity")
	}
	slices.SortFunc(ev.Ranges, func(a, b machineio.RetainedRange) int { return cmp.Compare(a.Start, b.Start) })
	return ev, nil
}
