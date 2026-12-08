Historical screenshot note: the four retained PNGs show the original synthetic
fieldset UI before #1226 integration. They contain made-up data and are not
claimed as final composed-row visual evidence. Current interaction validation
uses the rebuilt committed page and the named EN/JA browser tests below.

# Ordinary-worker effort preference evidence

Issue #1175. The authoritative preference inventory and boundary split precede
the operation: supervisor policy is #1229; agent/model/provider selection is
#1230. This PR implements only a scoped future ordinary-worker effort default.
It does not implement or claim those separate capabilities.

All four PNGs come from `TestDashboardWorkerEffortSettings`, a disposable
loopback page with made-up accounts, agent/channel names and API values.
Before images show the explicit current read; narrow after images show the
saved, read-back value after refusal/mismatch/failure recovery and keyboard save.
No production data, agent, daemon, tmux or provider was used.

Focused Linux evidence:

- Core preference and existing proposal regressions pass, including actual
  recorded future Start effort, explicit effort/other-agent/confined exclusion,
  preserved ModelOf, owner/scope/operation/proposal/text restrictions, invalid
  and stale versions, exact read-back, same-value/clear revisions and source
  invalidation. Reading/saving leaves existing sessions, policy and workers alone.
- Fresh independent implementation and authority reviews found the same pending
  proposal bug: a stored empty effort could be re-resolved on approval. Approved
  proposals now bypass current preferences, including empty values. Regressions
  exercise both empty and selected stored effort across a later preference save.
- An accepted Start key returns its existing thread before reading preferences,
  even after the preference table fails. A fake resume runner observes the
  recorded old-session effort after a new preference is saved and the actual
  core Send/wake path resumes that session. This is synthetic core/runner-source
  evidence, not a native/provider launch claim.
- Actual in-process HTTP tests retain owner/scoped authority, exact read-back,
  invalid/stale/refused/storage-error states, Origin, scoped-member exclusion and
  expired web action proof. Store open/upgrade checks preserve existing tables
  and names.
- EN/JA committed-page interactions pass: no write on opening/reading/selecting,
  successful save/read-back, POST refusal, mismatched committed version, failed
  GET after POST success, recovery and narrow keyboard Save.
- Pinned Node 24.22.1 npm checks: 197 pass, zero skips/failures; the committed
  build is byte-identical on a second build. Formatting, serialized vet and
  diff checks pass.

Disposable compiling negative controls fail their intended assertions when
removing owner comparison, version comparison, actual launch consumption,
approved-proposal freezing, or the UI's committed-version read-back comparison.
Repository source/assets are never replaced by these controls. Preliminary
fixture/JSX and compile errors were corrected; they are not regression proof.

The existing pinned desktop companion cannot compose regenerated page assets
without its owner's coordinated handoff; that actual-main gate remains blocking.
No donor branch, companion/pin/workflow change or gate waiver is included.
Exact final independent reviews, mandatory Claude review and full ready-head /
actual-main CI remain distinct gates. No local full Go or tmux suite was run.

## Resumed option (a) generation repair

Predecessor #1226 Full Done and bounded Settings/catalog/browser/output release
are recorded by405 in comments7468282653 and7468299494. Existing #1235 is
continued from2977db99 on actual accepted main939630cc; no unmerged donor branch,
#1236 model-control code or #1801 configuration source is imported.

The separate generation journal retires observed model/effort/agent/client/owner
and scope-removal returns. A12-case synthetic A-B-A regression varies only the
intermediate change and whether a SQLite trigger lets its source write commit.
Recorded B retires effort/version and refuses stale saves. Unrecorded B preserves
ordinary pending fake recovery and permits A's exact saved effort/version to
return. Removed scopes retain existing recovery refusal while still recording a
tombstone; the original test incorrectly expected removed-scope launch and was
corrected, without changing recovery policy.

Healthy database close/reopen, old/uninitialized Core refusal, failed-observer
retry refusal, value-table failure independent of source history, concurrent
initialization and invalid/canceled save rollback boundaries are covered. The
inner read checks the frozen observation in the value transaction, without a
source-observer mutex/transaction lock inversion. A successful unchanged restart
keeps the override/version; source observation does not return an error to
ordinary Recover.

Three compiling overlays demonstrate causal assertions: removing the generation
from value binding fails all six recorded-return cases; rotating every startup
fails healthy reopen persistence; making Recover consult the failed-source latch
fails pending ordinary recovery. Product source is unchanged by these controls.

Focused serial WorkerEffort core, HTTP and store/open tests pass. Core observer
concurrency race passes. EN/JA WorkerEffort Settings, SettingsOverview and retained
ChannelName Settings browser interactions pass against the rebuilt composed page.
Pinned Node24.22.1 install/check (251 tests) and build pass; Settings rows retain
all integrated channel-name/conversation-limit controls and the shared select
assertion allow-list. No local full gate, tmux, provider/native/configuration,
live agent/service or deployment action was performed.

The existing model-control transaction bridge remains provisional and unactivated;
this is not evidence for its target producer, adapter pair validation or protocol.
Final reviewed source/CI tuple and exact remaining gates are recorded on the PR;
prior reviews cover their old heads only. Mandatory actual Claude and DISTINCT
privacy/authority receipts, exact405 train and newest containing-main CI/native
execution/ancestry/closure remain required.

Fresh review found three additional boundaries. Existing chat/wire Start must keep
working in legacy embedders that have not enabled preference observation; those
Cores still cannot read/save preferences or lazily acquire authority. Approval
must retain recorded effort even when an empty stored value meets changed
configuration. A canceled value read must preserve its context error instead of
permanently disabling the journal for the entire Core. New regressions fail at
all three assertions before their local helper fixes. Real journal failures stay
fail-closed; explicit startup, generation fencing and ordinary Recover are
unchanged. No chat/wire/runner runtime source or proposal-authority hunk changes.

The first full touched-package batch on the pre-review-fix snapshot failed:
core reported new-scope inventory refusals, dashboard reported uninitialized
embedding Start refusals, and the report-tracker upgrade test assumed no later
migration could be appended. No pass is claimed for that batch. The compatibility
repair keeps configured defaults for unobserved scopes without enabling their
preference editor. The tracker test retains its exact three migration-name/order
checks and data preservation assertions, while its final version assertion now
checks the actual full migration count. No tracker schema or authority changes.

## Actual-prefix refill integration

The previous #1803 dependency is lifted by its actual merge03d8c60c and405's
bounded release7500812495 / full completion7502537736. Actual main6169d7af is
merged normally into this existing branch, preserving the whole landed prefix;
no unmerged source, active train or proof pin is imported/changed.

`TestWorkerEffortOutsideProposalsKeepResolvedValue` covers an initially marked
caller and a mark arriving at the input-hook/transaction boundary. The late case
changes the saved preference after the first resolution; approval still uses the
original high effort despite both preference and config drift. The replay test
drops the optional source table after accepting a key, then marks the caller;
replay must return the same thread without a proposal or preference read. Existing
Outside authority/rollback/dedup tests remain intact. The own store upgrade test
requires the landed marks/quiet order and preserves a real synthetic quiet hold.

Four compiling overlays are used as causal controls: discard the selected effort
in the direct proposal; discard it only in the transaction fallback; re-resolve
on the fallback after the hook changes the preference; move resolution before
accepted-key lookup. Each must fail its corresponding interaction assertion.
These controls do not modify source or substitute for current-head reviews/CI.
Prior source reviews cover7d90df5d only; the new integration delta requires fresh
independent Sol/medium, actual vendor and distinct authority/migration coverage.
No local full suite, native/provider/config/live/deployment action is performed.
