# Rejected steer recovery (#1366)

A rejected steer remains written until its fallback is actually submitted.
The runner now persists the exact per-input command atomically with that
marker. A new codec receives all pending command identities before retained
output replay, retains their response outcomes without cache eviction, and
restores the complete arrival-ordered set before resolving any sibling.
Positive rejection permits a later fallback; an accepted request is
acknowledged without resubmission. Missing evidence never permits a retry.

## Durable boundary

`Actions.InputCommands` is opt-in and opaque to core. The initial input and
pending rows carry the same contract. Old rows without commands retain their
existing written-input behavior; deferred IdleOnly input keeps its separate
receipt contract. A definitely unsent write clears its evidence. Each new
write replaces evidence atomically with the marker. In particular, a fallback
turn/start clears the old rejected turn/steer correlation before host I/O.
A changed command starts a new delivery budget; recording the same attempt
again preserves its original timestamp. A fallback cannot inherit the
rejected steer's expired budget on another reconnect.

Preparation validates and pins the complete pending set without submitting
requests, creating caller events, or advancing the allocator. At each actual
request allocation, `write` skips only the exact pinned IDs it reaches. Earlier
handshake requests and the confined instruction injection retain their original
IDs and bytes. Retained rate-limit or interrupted-turn notifications cannot
consume pending steer identities. Restoration validates the unchanged complete
set, original input identity/text, thread, request identity and consistent
outcome. It restores all siblings before applying accepted/refused transitions,
and never writes.
Normal runner scheduling submits the eligible fallback after native completion.
An exact recorded steer cannot be acknowledged by an equal-text notification.

A restored ACK commits before normal I/O resumes. Storage or restoration
failure retains the pending rows, sets the existing I/O pause/rebuild fence,
and reconstructs from retained output on recovery. Malformed stored evidence
prevents even a partial written-input handoff. This changes a durable recovery
boundary and requires a separate authority/data-integrity review.

## Composition

The implementation includes #1341's actual merge
`2284f13c353fa5266fa3318048765fb9d6c8c21e`, under its owner's
[original reservation](https://github.com/yousan/hataori/issues/1366#issuecomment-7345166191)
and [explicit release](https://github.com/yousan/hataori/issues/1366#issuecomment-7346894241).
Its original ordering tests remain unchanged. Retained refusals still wait for
outstanding siblings and move in arrival order ahead of later queued input.
#1325's actual-main validation remains that owner's separate responsibility.

## Evidence and capture limit

- `TestRejectedSteerDurableReconnect` uses the real pending-input schema,
  closes/reopens the database, and reconstructs a fresh codec. It exercises
  the decoded `inputSteerFailed` transition, proves one fallback with the
  original ID and exact text, then closes/reopens again after the fallback
  write and verifies no second submission. It does not decode a fabricated
  provider response or claim a full daemon/process restart.
- `TestWrittenSteerRecoveryKeepsSiblingOrder` adds 16 durable cases: both
  response orders, both-rejected/mixed/both-accepted siblings, one or both
  replies retained before restart, and later queued C. Existing #1341 tests
  retain the wider native-completion and ordinary-C permutations.
- `TestAcceptedSteerDurableReconnect` exercises the real runner's read,
  commit, warm replay and written handoff with the genuine steer capture.
  It covers unread/decoded/committed ACKs, retained ACK reconstruction, and
  injected ACK commit failure, with two reconnects and no duplicate input.
- `TestWrittenSteerRecoveryReservesIDsBeforeReplay` uses unchanged captured
  rate-limit and interrupted-turn notifications across a database close/reopen.
  Both retained and later decoded refusal transitions restore successfully and
  deliver the original ID/text once. The accepted runner regression also keeps
  a captured rate-limit notification before retained, unread, or absent replies;
  an absent reply stays pending until the genuine acceptance arrives.
- `TestConfinedWrittenSteerReplay` closes/reopens the database with two pending
  steers. It composes the genuine confined handshake, instruction ACK, native
  turn, steer ACK and rate-limit captures, relocating only request and thread
  correlation IDs. It covers original injection IDs 4 and 5, with a later
  rate-limit response retained, unread or absent. Only the original ACK opens
  the gate, no live Tick reinjects instructions, and a rejected/accepted pair
  retains its exact input identity and literal text. Negative controls withhold
  the ACK, relocate it to the wrong ID, or supply a genuine nonempty result at
  the gate ID; none authorizes a turn. These are composite capture controls,
  not a newly captured end-to-end session.
- Runner persistence tests independently close/reopen the database, preserve
  opaque binary commands and original ID/text, prove transaction rollback,
  clear superseded evidence, and reject corrupt metadata before handoff.
- Exact-evidence state tests reject changed text/request/thread, conflicting
  replies, incomplete sets and duplicate identities. Unknown replies and
  equal text cannot authorize resubmission or acknowledgement.

No captured rejected `turn/steer` response exists in the repository or the
original issue evidence. Rejection coverage therefore uses decoded state
transitions, not captured-wire proof. The existing generic error decoding is
unchanged; the recovery dispatch consumes that decoded refusal. Accepted
response decoding uses `testdata/0.163.0/steer/wire.jsonl`, relocating only the
request ID. No rejection payload was invented and no provider was contacted.

A source overlay replacing restoration with the old written/waiting behavior
makes `TestRejectedSteerDurableReconnect` fail with no fallback submission.
The restored implementation passes. Removing only the allocation-time skip
makes the four non-confined notification/refusal cases and three notification/ACK
runner cases fail with `request identity is already used`. Reinstating the
pre-replay allocator jump from `79e467f9` makes all six confined replay cases
fail: the original instruction ACK no longer matches, a later response can close
the session, or a live Tick repeats the injection. Reverting the runner
persistence hook also makes its database-reopen regression fail with missing
correlation. Source overlays leave the working source untouched.

The earlier implementation and authority reviews remain historical evidence.
The confined allocator repair requires fresh final-head reviews. Nonblocking
notes remain: broad JSON-RPC error authority, stricter success matching,
legacy-before-correlated handoff, implicit ACK-fence release, no conflict
backoff, and legacy request-ID reuse. The notification regression covers
correlated IDs only. The rejected-wire capture acceptance gate is explicitly
held: the owner and acceptor must accept its state-transition-only evidence
before merge, or valid capture evidence must arrive through an authorized route.
No new capture or provider invocation is part of this change.

Final-head other-vendor review, retained independent Codex coverage, explicit
Claude gates, separate authority/data-integrity review, full applicable ready
CI, current-main own-diff/composition checks, ordinary authorized merge,
actual-main CI and issue closure remain required. Draft feedback is not full
validation.
