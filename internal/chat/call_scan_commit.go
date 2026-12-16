package chat

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/store"
)

// The caller binds the normalized scan to this exact client/channel and to the
// revision read before scanning. NextCursor is caller-supplied opaque metadata,
// never inferred from references, scan reasons or callback errors.
type callScanCommitOptions struct {
	Client, Channel string
	Revision        int64
	NextCursor      string
}

// commitCallScan is a transaction boundary, not call recognition or authority.
// apply is trusted, already-authorized work: it must use only the supplied tx
// for writes, leave transaction ownership here and perform no external effects.
// Even an empty completed scan advances once. A stale revision or any callback
// or checkpoint error aborts all writes; a caller must rescan before retrying.
func commitCallScan(ctx context.Context, s *store.Store, options callScanCommitOptions, scan callScanResult,
	apply func(context.Context, *store.Tx, callTraversalDelta) error) error {
	if ctx == nil || s == nil || apply == nil || options.Client == "" || options.Channel == "" {
		return errors.New("chat: invalid call scan commit inputs")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !scan.Status.Exhausted || scan.Status.Unsearched || scan.Status.Discard {
		return errors.New("chat: call scan is not complete")
	}
	for _, conv := range scan.References.Candidates {
		if conv.Channel != options.Channel {
			return errors.New("chat: foreign call scan channel")
		}
	}
	for _, ref := range scan.References.Messages {
		if ref.Conv.Channel != options.Channel {
			return errors.New("chat: foreign call scan channel")
		}
	}
	return s.Update(ctx, func(tx *store.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := apply(ctx, tx, scan.References); err != nil {
			return err
		}
		return tx.AdvanceCallScan(ctx, options.Client, options.Channel, options.Revision, options.NextCursor)
	})
}
