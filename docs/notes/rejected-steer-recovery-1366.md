# Rejected steer recovery (#1366)

This is an implementation checkpoint, not a completed fix. It is separate
from the response-order fix in #1325 / #1341.

## Durable correlation

The runner can persist exact command bytes per input atomically with the
written marker. Reconnect returns them as `agent.Input.Command`, alongside
the original ID, text, and write timestamp. Core treats those bytes as
opaque evidence. They do not authorize repeating an uncertain write.

`Actions.InputCommands` is opt-in. Older rows and adapters without command
evidence retain their existing written-input behavior. A definitely unsent
write clears its command evidence. A subsequent write replaces the evidence
in the same transaction as its marker, preventing correlation against a
previous attempt. The initial input uses the same contract.

The focused runner tests close and reopen the database, restore the inputs,
check exact binary command preservation and original ID/text, and inject a
late transaction failure to prove rollback across all inputs. Reverting the
ordinary action's persistence hook makes the reconnect test fail. These tests
do not decode provider output and do not establish the complete issue's
restart or exactly-once criteria.

## Remaining codec integration

1. Record each emitted steer's command against its input ID. Replace that
   evidence when its fallback turn is written.
2. Load all written input correlations before retained response decoding,
   or retain exact response evidence for all those identified requests.
   A bounded general response cache must not silently evict a pending
   input's only rejection evidence.
3. Reconstruct the complete pending steer set before resolving replies.
   Preserve accepted siblings and original arrival positions. Restoration
   must not flush a partially reconstructed set or write during warm replay.
4. Use #1341's retained-refusal ordering to release the rejected inputs
   after outstanding siblings resolve. Preserve the original input identity
   and text; retire or replace old request correlation before another
   restart can replay a stale rejection against an already submitted fallback.
5. Propagate restoration/commit failures so no input acknowledgement or
   retry can pass an uncommitted durable boundary. Missing or ambiguous
   response evidence is never permission to resend.

The exact reserved hunks and release are recorded by the #1341 owner in
[the original handoff](https://github.com/yousan/hataori/issues/1366#issuecomment-7345166191).
The `pendingInput.refused` semantics, `inputSteerFailed`, the accepted-reply
reconciliation hook, and `requeueRefusedSteers` remain with that owner until
#1341 merges and its actual merge SHA is identified. No donor has been
imported. Compose against that merged baseline before integrating those hunks.

## Completion evidence still required

The full regression must use the real pending-input store, retained output,
and reconnect path. Cover a rejection before restart, an accepted-steer
control, a second restart after fallback submission, and mixed siblings in
both response orders with later queued input. Decode only captured provider
responses, and show the rejected-steer regression fails with the fix reverted.
Retain #1341's original ordering and accepted-sibling tests unchanged.

Independent other-vendor final-head review, retained independent Codex
coverage, a separate authority/data-integrity review of the durable replay
boundary, and every explicit Claude gate remain required. Then obtain full
applicable ready-head CI, current-main own-diff and composition evidence,
an ordinary authorized review-gated merge after the owner's release, actual
main CI on the merge SHA, and issue closure. Draft checks are development
feedback only.
