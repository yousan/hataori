# Internal native turn attribution

An accepted Send can open a machine turn before its native prompt is reported.
A late native completion must not end that later turn. Native prompt identity
alone is insufficient after reconnect: committed input cleanup removes the
pending rows that previously distinguished ownership from joining.

The optional `agent.TurnAttributor` contract carries metadata only. Existing
`pending_inputs.origin.turn` and `FirstInput.TurnID` determine which caller turn
an undelivered input's cleanup may end; zero origin means joining. Attribution
observes the resulting actual open turn, without treating an old input's
ownership as a new turn boundary. The runner supplies current durable turn
context before decoding, including before pending delivery. Input and Written
restoration keep their existing delivery and editor behavior.

Native starts carry an internal opaque key. The runner binds each start to the
actual open turn after `Machine.ApplyTx`, including starts that join a caller
turn and multiple starts in one batch. Completions carry that expected turn;
the machine refuses a different or unresolved native target. Codec guards run
before completion text, question withdrawal, task replacement or transcript
interrupt effects.

A question blocks its current machine turn without ending the native prompt.
An existing durable Answer, or an applied RequestWithdrawn, explicitly continues
that prompt into the new machine turn. A new Send never supplies this proof.
This also applies to a question restored from a pre-contract journal: its
waiting native identity and the new durable Answer establish a fresh binding
without recovering the older machine outcome. Withdrawal or interrupt of that
exact waiting prompt likewise establishes its actual successor segment.

## Ordered journal

The existing `session_reads` journal stores, in the same transaction as native
events, read offsets and pending-input cleanup:

1. Attribution context before decoding.
2. The unchanged raw source ranges in their original order.
3. Bindings confirmed by the machine.

Private records use path `@turn-attribution/v1:` followed by base64url JSON, with
both offsets exactly `-1`. Ordinary external source ranges have nonnegative
offsets; a file named like a private record remains a file. Private records are
validated before replay and never passed to file I/O or Follow. Persisted native
bindings are positive machine IDs; zero is only an uncommitted start within a
batch. Only the active native binding is retained, keeping each record bounded.

Warm replay applies context, raw ranges and resulting bindings chronologically.
Metadata restoration returns no Actions and neither ACKs nor consumes inputs,
pastes text, reconstructs holds, or changes requests. Existing pending Written
restoration remains separate. Journal lifetime follows the existing per-agent
read journal; there is no SQL schema or public protocol change.

Pre-contract journals contain no historical native-to-machine binding. A replayed
start without a binding is unknown, not a provisional new start in the next live
batch. Its machine completion is conservatively ignored; the implementation does not
guess from text, timestamps, editor holds or the latest open turn. A new native
start establishes a fresh verified segment. This safety fallback cannot recover
every pre-contract in-flight completion; it does not claim otherwise.

An end for the exact native prompt still running in the codec settles that
native lifecycle even when its machine binding is unknown or obsolete. It
publishes no completion, text, task replacement or question withdrawal, but
allows the existing delivery gates to consider queued input again. An end for
a different native prompt does not settle the current lifecycle. Replaying
the same journal preserves this distinction without restoring delivery effects.

An initially taken-in window can miss the start of its running prompt. While
there is no open machine turn and no previously observed native lifecycle,
its output is preserved; its unresolved end still cannot complete a machine
turn. Once either boundary is established, the ordinary stale guard applies.
Rejected ends discard that prompt's held text. A rejected transcript interrupt
also records abandonment, preventing an earlier question hook read afterward
from reopening an interrupted request.
