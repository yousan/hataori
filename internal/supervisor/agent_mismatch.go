package supervisor

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
)

// AgentMismatchKeyPrefix begins the key of the owner's notice that a
// scope's live supervisor thread runs another agent than the config names.
const AgentMismatchKeyPrefix = "supervisor-agent-mismatch:"

// AgentMismatchNotice is the owner's notice that thread, the live
// supervisor thread of scope, runs the agent running and not configured,
// the one the config names.
func AgentMismatchNotice(scope string, thread control.ThreadID, running, configured string) string {
	return fmt.Sprintf("The supervisor of scope %s is configured to run %s, but its thread %d still runs %s, "+
		"and resuming it keeps running %s. Close the old supervisor thread; the next start of the daemon opens a new one on %s.",
		scope, configured, thread, running, running, configured)
}

// checkAgent tells the owner, once, and logs when thread, the live
// supervisor thread of scope that StartOne returns, runs another agent than
// the scope's configured one: its resume keeps launching its session's
// agent, not the config's. A session that the configured fallback chose is
// no mismatch. It neither closes the thread nor refuses it.
func (s *Sessions) checkAgent(ctx context.Context, scope string, thread control.ThreadID) {
	running, configured, err := s.agentMismatch(ctx, scope, thread)
	if err != nil {
		s.Log.Warn("supervisor: could not compare the supervisor thread's agent with the config", "scope", scope, "thread", int64(thread), "err", err)
		return
	}
	if running == "" {
		return
	}
	s.Log.Error("the supervisor's thread runs another agent than the config names; close it, and the next start of the daemon opens a new one on the configured agent",
		"scope", scope, "thread", int64(thread), "agent", running, "configured", configured)
	if s.Tell == nil {
		return
	}
	key := fmt.Sprintf("%s%s:%d:%s", AgentMismatchKeyPrefix, scope, thread, configured)
	if err := s.Tell(ctx, key, AgentMismatchNotice(scope, thread, running, configured)); err != nil && !errors.Is(err, context.Canceled) {
		s.Log.Error("supervisor: telling the owner of the supervisor thread's agent", "scope", scope, "thread", int64(thread), "err", err)
	}
}

// agentMismatch returns the agent of thread's newest session and the
// scope's configured agent when they differ and the configured fallback did
// not choose that session; empty strings otherwise, as for a thread with no
// session yet or an instance with no default agent.
func (s *Sessions) agentMismatch(ctx context.Context, scope string, thread control.ThreadID) (string, string, error) {
	sv := s.Scopes[scope]
	configured := cmp.Or(sv.Agent, s.Core.Agent)
	if configured == "" {
		return "", "", nil
	}
	var running string
	err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT agent FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1`, int64(thread)).Scan(&running)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if running == configured {
		return "", "", nil
	}
	if sv.Fallback != nil && running == sv.Fallback.Agent {
		chosen, err := s.onFallback(ctx, scope, thread)
		if err != nil || chosen {
			return "", "", err
		}
	}
	return running, configured, nil
}

// onFallback reports whether the configured fallback's selection of
// thread is on the fallback now.
func (s *Sessions) onFallback(ctx context.Context, scope string, thread control.ThreadID) (bool, error) {
	var raw string
	err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT state FROM supervisor_fallbacks WHERE scope = ? AND thread = ?`, scope, int64(thread)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var r fallbackRuntime
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return false, err
	}
	return r.State.Thread == thread && r.State.Role == fallbackRoleFallback, nil
}
