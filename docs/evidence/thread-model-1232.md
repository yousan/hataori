# Existing-thread selection checkpoint (#1232)

This branch is an incomplete, inactive checkpoint for #1232 under #1233.
It does not implement the chat command yet and must not merge as completion
of the issue. The journal migration is intentionally not registered, and
there is no new runtime caller, command registration, permission grant,
process operation, default resolver, public protocol or UI change.

## Ownership and integration

The #1232 implementer owns this issue. #1230 / PR #1236 retains the
shared model-control checker, adapter compatibility contract and single
chat target dispatcher. #1175 retains its own owner. The published contract at
`c14795181eb8a07bbc357a0113b5efb562cc47a6` was inspected; no donor source is
included in this branch. The store types here are internal journal records,
not a second control API, compatibility validator or authority policy.

Before exposing writes, compose these exact seams with their owners:

1. In #1230's `authorizeModelControl`, extend only target resolution for
   `ModelThread`, consuming existing scope/private-read/OrdinaryOnly checks.
   Keep its single current-person/operation/owner path. Resolve the immutable
   agent from the current session, not the scope's future-worker default.
   Authorization is needed for reads, writes, duplicate receipts, cancellation,
   application and recovery. Persisted authority tuples are never grants.
2. In #1230's `modelCommandSpec` and `modelPreferences` target dispatch, allow
   an omitted target only for a linked thread and add one thread handler.
   Keep the existing trigger parser, private rendering and explicit scope
   handler. Coordinate when/cancel/revision syntax there; no second registration.
3. In `core.send`'s write transaction, after determining whether the input
   is an exact permitted answer but before `accepted = true`, check the
   selection barrier. Key acceptance and input attachment/hook work must not
   create an admission bypass. Deferred management work remains queued, not
   acknowledged as delivered. #873 owns typed-answer/private policy; do not
   treat an ordinary typed message as a new answer grant.
4. Under the runner's `lv.mu` and the same store transaction as admission,
   consume #1040/#1111's exact native-turn/open-question boundary. Check
   first/unreported input, pending delivery, background work and current host
   attachment. Missing host metadata refuses. Existing `attached` comments
   explicitly allow an unresponsive local host to look detached; that is
   insufficient evidence for a model change. #826 owns resident-cap sleep;
   #1188 owns confined version refusal notification. Do not call Stop or the
   existing Resume fallback as a model-change substitute.
5. Register `sessionSelectionMigration` only after agreeing the append slot
   with #1230/#1175 and the other current schema owners. Integrate per-session
   override precedence at launch/resume with #1229's supervisor resolver and
   #1175's independent ordinary-default resolver, without editing their hunks.

The shared #1230 types and checker are not on this branch's main baseline.
The exact shared-hunk requests are recorded on #1230; these insertions await
its owner, rather than copying the donor branch or implementing another checker.

## Journal behavior

`internal/store/session_selection.go` supplies transaction-only persistence:

- One pending intent per immutable session/native identity, exact monotonic
  revision, explicit replacement/cancellation, per-field omission and clear.
- Actor/authority/configuration/capability/execution-target bindings, requested
  pair and resolution source, distinct from verified actual pair and applied
  overrides. Binding revisions must be monotonically issued by integration;
  recomputed value hashes cannot prove absence of ABA.
- Immutable original request receipts and per-transition history; duplicate
  IDs return the original receipt, not a fabricated current success.
- Pending -> applying is committed before native I/O. Reconnect turns an
  ambiguous application into unknown; it never grants a second dispatch.
- Only authoritative exact native/pair readback can record applied. Missing
  model/effort/identity/provenance stays unknown and keeps the input barrier.
  A positively proved no-effect refusal may become failed. Revocation or a
  changed binding before dispatch invalidates pending work; after dispatch
  it retains unknown because native application cannot be assumed absent.
  Exact readback bound to the attempt, taken on the current target and
  capability, always ends unknown: the observed pair is recorded as actual,
  the intent becomes applied when it equals the request and failed (naming
  the observed pair) otherwise. If the current resolved pair or target has
  moved since the request, the reason says so and a new intent is needed;
  the fence does not stay.

The transaction helpers do not perform authorization, adapter validation,
confinement attestation or runner locking. Those are mandatory integration
preconditions through the shared contract, not implied by successful storage.
A `SelectionResolved` or `SelectionEvidence` must never be accepted from a
frontend. Runtime Send/Answer/Stop concurrency is not tested by journal tests.

## Native evidence

The retained Codex `0.163.0/resume/wire.jsonl` has a thread/resume request
with only threadId, and a response containing the same native ID plus exact
Luna/low fields. This proves ordinary same-selection resume readback, not a
changed-model/effort resume, confined reattestation, remote support or any
in-session selection operation. Existing-session support in #1230 is unknown.
No supported application mechanism is claimed by this checkpoint. Additional
sanitized real captures must come through the authorized evidence lane;
no live provider, production or credential inspection was performed.

## Validation and remaining acceptance

Focused synthetic journal tests cover crash boundaries and reopen, durable
original receipts/history, duplicate payload conflicts, concurrent CAS,
stale/ABA revisions, replacement/cancel, transaction rollback, explicit clear
and omitted-field retention, busy/attachment/unknown boundary refusal,
revocation/config/capability/identity invalidation and exact readback refusal.
These are storage/state tests, not claims of real runner or adapter behavior.

Still required: shared checker/dispatcher handoff; actual command/read/privacy
integration; authoritative installed target capability metadata; capture-backed
apply mechanism; Send/Answer/Stop/deferred input and runner delivery integration;
sleep/resume override persistence in launch selection; recovery at real native
I/O boundaries; protocol/golden changes if a public message is introduced;
independent implementation and separate authority/privacy reviews plus real
Claude review; exact ready-head full CI and actual-main full CI including
macOS; merge and issue closure. Existing owner/review holds are preserved.

## Review checkpoint and limits

Fresh independent Codex implementation review found missing reconciliation
exits and attempt reuse. Both were corrected, along with durable outcome
provenance. A separate fresh Codex authority/privacy review found no exposed
bypass in the dormant checkpoint and identified the missing monotonic revision
producer, target-bound recovery evidence and private rendering as integration
holds. Real Claude Opus 5.5 reviewed the supplied code with tools disabled.
Its concrete journal findings led to an explicit opaque dispatch identity
(no token on invalidation), persisted origin generation/target checks,
current-capability readback checks and idempotent unchanged unknown outcomes.
This is checkpoint review evidence, not final implementation clearance.

Several review suggestions are deliberately not adopted as new behavior:
unknown actual values cannot be accepted merely to unblock input; that would
weaken the issue's exact readback requirement. A newly replaced native identity
cannot inherit an old intent. Actual native replacement/close retirement still
needs its owned integration hook before activation. Revocation invalidation
already precedes the idle check in Begin, so it does not require an idle host;
a regression now asserts that invalidation produces no dispatch token even
with a wholly unknown boundary. Pending cancellation remains available through
current owner authority. No claim is made that asleep/background states have
a supported apply route: validation must refuse mechanisms without a proved
path, and the runner must drain input accepted before the intent without
reapplying the new-input fence to that queue.

Recovery is a startup reconciliation operation under the runner's lock, not
an unsynchronized sweep racing an active dispatcher. Native proof that loses
an expected-revision race must be reconciled at the current revision; it must
never cause another dispatch. Origin-generation correlation is persisted, but
only the future adapter integration can prove causal freshness and confinement.
Actual values are historical last-verified values, not current success while
an intent is applying/unknown. Public rendering must preserve that distinction.

No production delete of session/thread rows was found in the current source;
close/remove use retained records. The new foreign keys intentionally retain
receipt/history evidence. Recheck this against the final integration tree.

Completed local validation: full affected store package; focused journal
cases; focused concurrent-CAS race check; direct store-importer compilation
(ten packages, no runtime suites); gofmt and repository vet. Compiling negative
controls disabled binding revalidation, exact readback and attempt uniqueness;
each caused its focused regression tests to fail. Overlay files left repository
source unchanged. Draft CI and these tests cannot satisfy final Linux/macOS CI.
