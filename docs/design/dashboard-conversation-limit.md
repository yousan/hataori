# Scoped conversation concurrency operation

Issue #1176 configures exactly the existing per-scope conversation-turn cap.
Observed `/api/limits` provider reports and their age remain observations, never
configured spending or admission values. No provider, model, autonomy or budget
operation is added.

The optional in-process control.ConversationLimits capability exposes
GET /api/settings/conversation-limit?scope=KEY and POST accepting exactly scope,
version, limit and confirm. Limit is an integer 1–64 and confirm must equal it.
Only scopes with an already positive configured ConversationsAtOnce are eligible;
this cannot enable a supervisor or its scheduler. Read requires OpRead and write
requires the existing owner action OpTrust. Both recheck current person/instance
owner, caller scope/operation grants, dashboard binding, empty chat identity,
non-proposal and text-readable authority. Member/native routes exclude it.
Authenticated Host/Origin and recent web-action checks remain required.

A durable row holds cap, configuration binding and monotonically advancing
revision. Owner, configured client or configured cap changes invalidate it.
A mismatched binding is permanently retired with a revision advance on a
successful current-value read, and all saved bindings are checked before recovery, even
without dashboard reads or queued input. Returning source values cannot revive it.
Runtime configuration is immutable; failed saves roll back their transaction.
This metadata retirement never applies a new cap or notifies workers.
Compare, save, revision advance (including same-value saves) and exact read-back
are one immediate SQLite transaction. Invalid/unconfirmed input is 400, stale
version 409, denied access 403, unsupported API 501; storage errors are 500 without
storage details. No socket message/field/event or operation bit is added.

The existing noPlace and giveNext transactions read the effective cap when
admitting conversation turns. Saving explicitly notifies the existing scheduler
to reconsider queued input. Lowering never stops current turns, drops input or
changes queue ordering. Scopes with no configured cap and other thread kinds
retain their behavior. Reading has no scheduler notification or worker effect.

Settings requires a separate authorized Read before showing its editor. Save
requires a checkbox naming the actual old and new caps; changing the input
clears confirmation. Successful POST plus fresh GET must match the requested cap,
committed version and configured baseline before Saved is shown. Refused or
uncertain results require a new Read. The usage report remains visibly separate.

Independent implementation, separate privacy/authority and mandatory Claude
reviews, focused serial synthetic Linux checks, pinned committed build and full
exact ready-head/actual-main CI remain required. The pinned desktop generated
page integration gate is preserved. Operator rollout is separate.
