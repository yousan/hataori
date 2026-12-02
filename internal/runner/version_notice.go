package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/agent"
)

func (r *Runner) tellUnverifiedVersion(ctx context.Context, err error) {
	var mismatch *agent.UnverifiedVersionError
	if r.TellOwner == nil || !errors.As(err, &mismatch) {
		return
	}
	// Share the durable key across threads, wakes and daemon restarts, while
	// allowing a different installed or verified version its own notice.
	data, _ := json.Marshal(mismatch)
	key := fmt.Sprintf("unverified-cli:%x", sha256.Sum256(data))
	text := fmt.Sprintf("%s confined launch refused: installed CLI %q; verified CLI %q. Keep the verified executable in place and configure the adapter's command to its pinned absolute path before retrying the failed thread.", mismatch.Agent, mismatch.Installed, mismatch.Verified)
	if err := r.TellOwner(ctx, key, text); err != nil {
		r.Log.Error("runner: the owner could not be told about an unverified CLI", "agent", mismatch.Agent, "err", err)
	}
}
