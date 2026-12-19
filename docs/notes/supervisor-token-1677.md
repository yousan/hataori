# Supervisor tokens across an asleep restart

Issue: [#1677](https://github.com/yousan/hataori/issues/1677).

## Existing contract

A session retains its token value across sleep and resume. That does not
require a new daemon to bind the token of an asleep session before its next
launch. The existing restart guarantee covers an agent that kept running.
Keep that boundary; do not add asleep sessions to restart restoration to
satisfy a test's unconditional connection assertion.

Evidence predating this fix:

- [Decision 1 of #267](https://github.com/yousan/hataori/issues/267#issuecomment-6998954294)
  chooses a token per supervisor session. It does not grant asleep sessions
  access after restart.
- Merged [PR #391](https://github.com/yousan/hataori/pull/391), which implemented
  #270, explicitly restores tokens of **live sessions** so the agent and MCP
  server that kept running retain their tools. Its sleep test resumes the
  session before using its tools.
- [Design section 7.1](../design/overview.md#71-supervisor-agent) preserves
  the same token value at each launch and restores it so an agent that kept
  running retains its tools.
- `Sessions.Restore` and `Core.LiveConfined` implement that boundary:
  `creating`, `idle`, `running`, and `waiting` qualify; `asleep`, `failed`,
  `closed`, and `removed` do not. The restoration comment and selection date
  back to commit `3473dc03b`, rather than the parallel-test changes.
- `Sessions.Confine` binds the persisted token at each launch. Closing a
  session revokes its binding; a new session supersedes the old token.

This conclusion preserves the existing implementation. It does not establish
a new promise that sleeping itself immediately revokes a binding in the same
daemon, or that a token file alone grants access. Confinement, caller identity,
scope, close/reopen, and replacement checks continue to apply.

## Reproducible sequence

`TestSupervisorTokenAfterSleepRestart` uses the existing waker boundaries:

1. Start the supervisor and finish a worker turn in its scope.
2. Advance the fixture's quiet-period clock. `waking.toSleep` commits the
   supervisor's asleep state. Stop the waker at its `stored` hook, before
   the pending wake's `Send`.
3. Restart the daemon, holding the replay at `Waker.Before`. Verify the
   supervisor is still asleep. Its persisted token is refused as unknown.
4. Send an ordinary input as the owner. The confined resume binds the same
   token; it can read its own thread and cannot read another scope's thread.

No scheduler delay or increased timeout determines that order. The replay
barrier is released on cleanup and also observes cancellation.

The helper `resumeSupervisorForTokenCheck` establishes the live-launch
precondition for checking that closing a conversation leaves the supervisor's
own token alone. Omitting that helper in the deterministic regression is the
negative control: the original unconditional connection expectation fails
with `unknown token`. This reproduces a supported causal path, without
claiming that the original hosted failure recorded every intermediate state.

The original conversation test also invokes the waker's existing `Sleep`
callback before its short-idle restart. This fixes the own session's state
at that boundary without changing a timeout. Removing only its resume-helper
call then fails at the original own-token assertion with `unknown token`;
with that call present, the same test passes. The separate lifecycle test
proves the full stored-wake/replay sequence and the refusal before resume.

## Acceptance still required

The original hosted Linux failure and the eight non-reproducing serial runs
in #1677 remain evidence. They are not replaced by this focused regression.
`TestConversationIsConfinedWithATokenOfItsOwn` remains serial until **five
consecutive actual parallel runs on each hosted OS runner** pass. Serial
passes, skips, compilation, and a local full suite cannot satisfy that gate.

The original test establishes the live-launch precondition before closing
the conversation, preserving its check that closing one session does not
revoke another's token. It retains #1669's landed per-root core-reset line
and shared helpers. The new lifecycle test also uses per-root hooks.
Independent lifecycle-test evidence does not complete #1677: hosted parallel
acceptance, required reviews, exact-head integration, applicable
containing-main CI, merge, and issue closure are still required.
