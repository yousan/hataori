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
