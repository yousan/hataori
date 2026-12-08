# Model defaults independent checkpoint (#1230)

This is incomplete implementation evidence for draft PR #1236. The composed
effort service, authoritative execution-target observation, start insertion and
Settings mount await their narrow handoffs. There is no claim that any live
thread changed its model, that default changes are active, or that this head
is ready to merge. No provider, production, configuration, credential, host,
deployment or release action was performed.

## Implemented and checked

- Pure core authority and adapter-selection contract; current-person, explicit
  operation and scope checks, denied member/token/webhook mutations, and
  closed unimplemented targets.
- Model-only storage with CAS, durable clear revisions, sticky binding
  retirement, exact receipts, atomic rollback and reopen persistence.
- Transaction-composed model/effort operations using a synthetic effort seam;
  incompatible pairs, missing/stale versions, concurrent writes, capability
  changes, configuration ABA and revoked receipt replay fail closed.
- Ordinary resolver helper with per-field explicit choices and selected-agent
  precedence. Its caller's real start/proposal insertion is not implemented.
- One chat target dispatcher with private readback, strict human/argument
  binding and no agent-input fallback. Existing per-start model tests remain
  unchanged; new tests live in `model_preferences_command_test.go`.
- HTTP read/write routes through existing authentication, Origin and recent
  web-proof gates; fixed refusals hide partial views/internal errors.
- Unmounted Settings editor and EN/JA catalog entries. The pinned web check
  and build compile it; interactive UI behavior is not yet claimed as tested.
- Codex ordinary capability checks against the retained `start/wire.jsonl`
  response and independent confined catalog admission. No new captures or
  live probes were taken.

Focused synthetic/capture tests use `-p 1` and exact model-control test prefixes
in agent, Codex adapter, core, store, chat and dashboard. No local full suite or
tmux tests are used. Repository vet, formatting and diff checks are required
for each pushed checkpoint. The new concurrent CAS case is also checked with
the race detector. Reverse-dependency compilation/static analysis does not
replace final-head runtime CI.

Compiling negative controls were run and restored:

1. Removing current-owner authorization fails member/spoofed-owner tests.
2. Removing exact explicit-pair preservation fails model-substitution and
   effort-downgrade tests.
3. Removing expected-version comparison fails the stale-write test.
4. Removing durable revision advancement fails the clear/ABA test.
5. Removing the chat Person guard fails the same-ID webhook test.

The bounded execution-evidence continuation added synthetic missing-metadata
and mid-transaction change tests. The adapter-evidence-revision case failed on
the previous implementation: a changed validator revision with the same exact
pair was committed. Comparing the complete validated result before commit
fixes that case; both fields, revisions and receipts roll back on evidence
changes. The tests do not claim an actual target observation. Source/capture
coverage and the missing producer are documented in
[model-selection-observations.md](../design/model-selection-observations.md).

The subsequent provisional #1175 handoff agrees with the existing interface
but supplies no adapter/caller source or invalidation clearance. New synthetic
consumer tests cover legacy effort-version participation in combined CAS
(including clear and same-value edits), transaction-local pair resolution and
caller-owned rollback. They do not replace tests of the eventual real bridge,
legacy authority checks, Start ordering or durable source-generation history.
No production activation or shared-owner hunk changed.
Two compiling negative controls separately removed effort-version participation
from the combined token and the ordinary helper's stored-effort overlay. Each
new test failed at its intended assertion; both source files were restored
byte-for-byte. Only the new focused tests are rerun for this continuation;
prior full/checkpoint results are not promoted to new-head full CI evidence.

One intermediate combined check collided with the web build replacing its
embedded output directory and reported missing embed files. This was a check
ordering error, not passing evidence. The build and Go checks are serialized
afterward; only the completed rerun counts.

## Handoff and remaining gates

SAME213 retains #1175/#1235's effort table/helper, start resolver and Settings
hunks. The exact proposed transaction adapter and insertion contract are in
[model-control-contract.md](../design/model-control-contract.md). No shared
path implies source release and no donor branch was imported. #1229/#1232
remain separate owners' work.

The final composed implementation still needs independent Codex implementation
review, separate authority/privacy review and real-Claude review through the
authorized reviewer lane, including any added authority/session reach. Then
run the exact ready-head full gates, verify only this issue's diff against
current main, merge normally, verify the actual-main full Linux/macOS gates,
and close the issue. Existing desktop, provider/reviewer and integration holds
remain unchanged. No new maintainer approval gate is added.
