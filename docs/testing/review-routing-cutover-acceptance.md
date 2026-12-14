# Ordinary-review cutover verification matrix

This is the documentation-only preparation for
[#2439](https://github.com/yousan/hataori/issues/2439), part of
[#1318](https://github.com/yousan/hataori/issues/1318) under
[#1249](https://github.com/yousan/hataori/issues/1249). It inventories the
instructions that the #1318 cutover must reconcile, the transitions it must
cover and the evidence it must hold before cutover. **Every cutover and live
row below is NOT RUN.** This document changes no instruction, workflow,
connector setting, review policy or secret, sends no review request or
operator notification, and completes neither #1318 nor #1249. Its merge is not
evidence that the Actions route works or that the cutover may start.

## Checked merged baseline

Paths, rules, symbols and test names below were checked against merged main
**`3dd045b651ceb1dd3a9c1e851181372ab471fbbc`**. Issue and PR status was checked
on 2026-12-14. Recheck every row at the commit the cutover actually edits.
Open issue text supplies requirements, not implemented behavior; an open PR is
not activated policy.

| Contract | Merged source or recorded requirement |
| --- | --- |
| Approved ordinary-review policy | [#1249](https://github.com/yousan/hataori/issues/1249) "Approved policy": exactly one ordinary independent review by the other vendor per PR; Codex-written → Claude, Claude-written (`agent:claude-code`) → Codex; a fresh independent same-vendor session only after actual other-vendor quota exhaustion is established; arbitrary errors are not quota exhaustion; authority/privacy review and all explicit Claude gates stay mandatory and separate |
| Cutover scope | [#1318](https://github.com/yousan/hataori/issues/1318) acceptance criteria and dependencies (#1317; exact-hunk handoff from the current CI/docs owners) |
| Author provenance | [#1248](https://github.com/yousan/hataori/issues/1248) (closed); [author provenance contract](../development/review-author.md); [`cmd/internal/reviewauthor`](../../cmd/internal/reviewauthor/) |
| Request/result reduction | [`internal/reviewrequest`](../../internal/reviewrequest/request.go), merged through [PR #1544](https://github.com/yousan/hataori/pull/1544) for #1534. It performs no I/O or review execution and is not wired in |
| Actions review route | [#1317](https://github.com/yousan/hataori/issues/1317) is OPEN; [PR #2176](https://github.com/yousan/hataori/pull/2176) is an open draft. No review workflow exists on main |
| Merge and CI gates | [AGENTS.md](../../AGENTS.md), [merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md) |

At this baseline the new route is not live: #1317 has recorded no actual
final-SHA-bound successful review, the author entry's operator adoption is
pending ([review-author "Current status"](../development/review-author.md#operator-handoff-and-activation-evidence)),
and no exact-hunk handoff is recorded on #1318. Existing review coverage
therefore remains in effect, as review-author.md states.

## Instruction inventory

These are the repository locations whose current rules the #1318 cutover must
reconcile or deliberately leave unchanged. "Current rule" quotes or closely
summarizes the baseline text. "Cutover action" names what #1318 must decide; it
is not a change made here. Hunk ownership stays with the current CI/docs owners
until they hand it off.

| # | Location (baseline) | Current rule | Cutover action for #1318 |
| --- | --- | --- | --- |
| I1 | [`AGENTS.md`](../../AGENTS.md), "Workflow", merge-gate bullet | Merge only through the merge gate: cheap hosted checks, a local full-suite run of the merge result, "and the required reviews" | Required by #1249: state "an independent review by the other vendor (see the label)" here, keeping procedural detail in the linked merge gate; keep "required reviews" covering explicit, provider and authority reviews |
| I2 | [`CLAUDE.md`](../../CLAUDE.md) | Only imports `AGENTS.md`; nothing else may be added | No change; any rule goes in `AGENTS.md` |
| I3 | [`docs/testing.md`](../testing.md#the-merge-gate), merge gate item 4 "Reviews" | Every review the PR's body or issue requires is present for that head, with no blocking finding | Add the ordinary other-vendor review bound to the exact head without weakening "every review the body or issue requires" |
| I4 | [`docs/design/ci-policy.md`](../design/ci-policy.md), "Phase 1" final paragraph | Before merging, satisfy the merge gate on the final head, including "mandatory independent/provider/authority reviews" | Keep the three review kinds distinct; the ordinary review does not satisfy provider or authority reviews |
| I5 | `docs/design/ci-policy.md`, "Risk tiers" closing paragraph | "Any explicit existing Claude or other provider/authority gate is additional to this table. A profile, Codex review or cost target cannot replace it." | Unchanged meaning: an ordinary review, of either vendor, does not replace an explicit provider or authority gate |
| I6 | `docs/design/ci-policy.md`, "Measurements and review cadence" | Reuse a review only for the same role/provider and unchanged reviewed tuple and relevant diff; reuse never waives a mandatory provider review | Unchanged; T7/T8 below depend on it |
| I7 | [`docs/development/review-author.md`](../development/review-author.md), header and "Mandatory ready/re-request prerequisite" | Existing review coverage remains until #1249 demonstrates the new route and its owner records the cutover; a successful `hataori-review-author` run is mandatory immediately before ready/re-request; a worker's `gh pr ready`, connector mention or label change is not an accepted routing entry | Update the status lines only with recorded cutover evidence; keep the prerequisite and its refusal rules |
| I8 | `docs/development/review-author.md`, "Operator handoff and activation evidence" | Current status: operator entry/adoption and live activation proof pending; connector auto-review is disabled only by its operator after supervisor notice | Record actual adoption evidence or leave pending; do not report automated operation complete |
| I9 | [`internal/reviewrequest/request.go`](../../internal/reviewrequest/request.go) package comment | Reduces supplied facts into intents; performs no verification, I/O or review execution; deliberately not wired in | Unchanged by an instruction cutover; wiring belongs to #1317 |
| I10 | [`internal/supervisor/layer.md`](../../internal/supervisor/layer.md), order-writing rule | Keep "provider-specific review requirements" and other gates when writing or updating an order | Embedded instruction (code under the CI policy). No change expected; a change needs its own reviewed justification |
| I11 | [`docs/development/story-points.md`](../development/story-points.md), estimation rules | "Every existing explicit reviewer, provider (including Claude), approval and CI gate remains mandatory" | Unchanged |
| I12 | [`desktop/README.md`](../../desktop/README.md), "Required gates" | Task-specific gate list for #1072, including other-vendor/Claude and separate authority reviews | Historical, task-specific explicit gates; not rewritten by the cutover |
| I13 | Issue/PR-specific explicit gates in design and evidence records (for example the governing Claude review under #338 in [`docs/design/admin-metrics-plugin-revised.md`](../design/admin-metrics-plugin-revised.md)) | Explicit provider gates stated by an issue or decision | Remain in force; the cutover does not reinterpret them (see T15–T16) |
| I14 | `.github/workflows/` | No review workflow on main; the proposed `claude-review.yml` exists only in open PR #2176 | Not an instruction location for #1318; the route arrives through #1317 |
| I15 | `.github/` templates | No pull-request or issue templates exist in this repository | Nothing to reconcile here |

### External handoff (not repository text)

The parent names instructions maintained outside this repository: deployment
operating instructions, worker order templates and "New workers" text, and the
deployment tracker item #1249 calls ops #23. Their owners reconcile them; this
document does not copy, quote or locate them. The connector's auto-review
setting is likewise external: only its operator changes it, after both
migration changes are on main and the supervisor notifies them (#1249).

| # | External item | Handoff required before cutover |
| --- | --- | --- |
| X1 | Deployment operating instructions and order templates | Owner confirms the wording "an independent review by the other vendor (see the label)" is applied at the same time as I1/I3, and explicit Claude, authority/privacy, CI/main/Done gates stay |
| X2 | "New workers" text | Same as X1 |
| X3 | Ops #23 gate named by #1249 | Its owner confirms it is preserved |
| X4 | Connector auto-review | Operator disables it only after the supervisor's notice; until then T20 and T21 apply |

## Transition table

Each row has one determinate expected result. "Request" is whether the row's
case sends a new ordinary review request on the exact current head. "Counts"
is whether the row's result is the PR's one ordinary review evidence for that
head under the approved policy: the other-vendor review, or the fresh
independent same-vendor fallback after established quota exhaustion (T5). Explicit provider, authority/privacy and CI gates are never
discharged by any row. "Vendor A/B" are the reducer's fixed policy roles; the
mapping of real adapters to them is supplied by its caller and is not wired on
main. "Request: Yes" always means on an authorized event only: the PR's ready
event or a controlled explicit re-request for that exact head (#1249). A push,
a changed head or a changed binding alone never dispatches a review.

| # | Case | Request | Counts | Expected | Existing focused coverage | Live result |
| --- | --- | --- | --- | --- | --- | --- |
| T1 | Codex-authored head (no label after a successful reconciliation), ready, route live | Yes | Yes, on success | One Claude Actions review bound to the exact head | Eligibility and route selection: `TestRequestEligibility` ([`request_test.go`](../../internal/reviewrequest/request_test.go)) | NOT RUN — blocked by #1317 |
| T2 | Claude-authored head (`agent:claude-code`), ready | Yes | Yes, on success | `@codex review` through the existing connector; no Actions request | `TestRequestEligibility` (other route); label canonicalization: `TestNoncanonicalAuthorLabelCannotBecomeEitherVerifiedRoute` ([`binding_test.go`](../../cmd/internal/reviewauthor/binding_test.go)) | NOT RUN — blocked by #1317 and operator adoption of the #1248 entry |
| T3 | No label and no successful reconciliation | No | No | Absent label is not provenance; hold until `hataori-review-author` succeeds | Rule only in review-author.md "Reconciliation and refusal"; unknown draft/label state refusal: `TestDecodeRefusesUnknownDraftAndLabelState` | NOT RUN — blocked by operator adoption |
| T4 | Mixed, unknown or switched provider history | No | No | Reconciliation refuses with no label write; existing review coverage is kept; provenance resolved independently | `TestSourceUsesAllRecordedSessionsNotModelOrCurrentOnly`, `TestSourceRefusesUnownedOrMissingMetadata` ([`source_test.go`](../../cmd/internal/reviewauthor/source_test.go)) | NOT RUN — blocked by operator adoption |
| T5 | Actual other-vendor quota exhaustion established on the exact head | Yes (one fallback) | Yes, on fallback success | One fresh independent same-vendor session; a fallback that also reports exhaustion creates no further fallback | `TestResultEligibilityAndQuota` | NOT RUN — blocked by #1317; establishing exhaustion is an evidence gate per occurrence |
| T6 | Any other error: failure, timeout, unknown rate state, missing secret, fork | No | No | Never quota exhaustion or success. A refused request (missing secret, fork) records nothing, so a later eligible ready event or controlled re-request may request again; a recorded failed result retries only through T11 | `TestRequestEligibility` ("unavailable secret", "fork or unknown origin"), `TestResultEligibilityAndQuota` ("error" outcome) | NOT RUN — blocked by #1317 |
| T7 | Ordinary other-vendor review already supplied for the exact current head and unchanged diff, by the same role/provider (I6), for example by existing coverage | No | Yes | No second ordinary review; record the existing one with its head | Missing: no test binds a pre-existing review to the reducer state | NOT RUN — blocked by #1317 and the instruction-owner handoff |
| T8 | Ordinary review supplied only for an earlier head | Yes, for the new head, on its ready event or a controlled re-request only | No (the old one) | The new head needs its own result; the push itself sends nothing | `TestChangedBindingRequiresItsOwnResult` ("head") | NOT RUN — blocked by #1317 |
| T9 | Result arrives for a head that is no longer current | No | No | Stale result rejected; state unchanged | `TestResultEligibilityAndQuota` (changed head), `TestChangedBindingRequiresItsOwnResult` | NOT RUN — blocked by #1317 |
| T10 | Author binding changes on the same head (label corrected after reconciliation) | Yes, for the new binding, on a ready event (after the reconciliation in draft) or a controlled re-request only | No (the old one) | Route follows the new binding; old result rejected even if relabelled | `TestChangedBindingRequiresItsOwnResult` ("author", "revision") | NOT RUN — blocked by #1317 |
| T11 | Controlled explicit re-request after a failed result on the same head | Yes | Yes, on success | One new intent | `TestReplayRetryAndChangedHead` | NOT RUN — blocked by #1317 (controlled re-request entry) |
| T12 | Duplicate or racing request while one is pending or succeeded on the head | No | No (only the original) | Deduplicated; a suppressed request stays consumed after a later failure | `TestReplayRetryAndChangedHead`, `TestSuppressedRequestStaysConsumedAfterFailure` | NOT RUN — blocked by #1317 |
| T13 | A second ready event after a failure (not a controlled re-request) | No | No | Refused: retry requires a controlled re-request | `TestReplayRetryAndChangedHead` | NOT RUN — blocked by #1317 |
| T14 | Draft PR, push event or unknown event | No | No | No request; no success | `TestRequestEligibility` ("draft or unknown readiness", "push event", "unknown event") | NOT RUN — blocked by #1317 |
| T15 | Explicit Claude gate on a Claude-authored PR: the explicit Claude review itself | No (it is not an ordinary request; the ordinary Codex request is T2) | No | The explicit Claude review is still required and separate; the Codex ordinary review does not discharge it, and it is not a duplicate ordinary review | None (policy, not code) | NOT RUN — blocked by the cutover |
| T16 | Explicit Claude gate on a Codex-authored PR: the gate's Claude review | No (the ordinary Claude request is T1) | No, until the gate owner decides otherwise | The explicit gate stays. Whether one Claude Actions result may satisfy both the ordinary review and that gate is **not decided**; until the gate's owner decides, obtain the gate under its own terms | None | NOT RUN — blocked by a maintainer/gate-owner decision |
| T17 | Authority/privacy review required | No (it is not an ordinary request) | No | Separate review; never satisfied by an ordinary review result | None (policy) | NOT RUN — blocked by the cutover |
| T18 | Codex-authored PR after cutover: an extra local Codex ordinary review | No | No | The extra local Codex ordinary review ends (the ordinary review is T1's Claude review); a Codex review an issue explicitly requires remains | None | NOT RUN — blocked by the cutover |
| T20 | Connector auto-review still enabled during the transition; Claude-authored head with a Codex auto-review result on the exact current head | No | Yes (it is the Codex ordinary review) | No additional `@codex review` for that head | None | NOT RUN — blocked by #1317; observed only while auto-review is still enabled, before X4 |
| T21 | Connector auto-review still enabled during the transition; Codex-authored head with only a Codex auto-review result | Yes (the Claude request of T1) | No (same vendor) | The Claude ordinary review is still requested; the auto-review does not suppress it. Whether a same-vendor auto-review may serve as the T5 fallback is **not decided** here | None | NOT RUN — blocked by #1317 and, for the fallback question, a gate-owner decision; observed only while auto-review is still enabled, before X4 |

Until checklist items C1–C8 below are recorded, none of these rows governs a
real PR: existing review coverage stays in effect for every PR, and the new
rules are not applied early (review-author.md). The first observations (C9)
run after C8 while the connector's auto-review is still enabled, so T20 and
T21 are observable; the operator's disablement (C10) follows them.

Every row keeps exactly one ordinary review per exact head and binding. Rows
T15–T17 keep the separate gates; no row makes a green check stand in for a
review or a review stand in for CI.

### Missing end-to-end coverage

No merged test exercises the chain receipt → request reduction → review
execution → result acceptance. The merged `hataori-review-author` command
connects source reading, checkout verification, label reconciliation and its
receipt, but its operator adoption is pending and nothing on main passes its
receipt to review dispatch. The reducer is not wired in, and no review workflow
is merged. Dispatch and result acceptance are owned by #1317 (PR #2176, open). No test is added in this cut.

## Execution checklist (cutover gate)

The checklist has three stages. A missing item holds its stage and every later
one. Green static checks, a passing workflow, fixture tests or this document
cannot substitute for any item.

### Before any instruction hunk changes

Record this evidence on #1318 before the cutover PR edits an instruction.

| # | Requirement | Evidence to record | Status |
| --- | --- | --- | --- |
| C1 | #1317 merged | Exact merged route commit on main and its actual-main full CI result | NOT RUN — blocked by #1317 / PR #2176 |
| C2 | Actual Actions route success | An actual successful review result bound to a real PR's final head SHA, with the run and head recorded | NOT RUN — blocked by #1317 |
| C3 | Author entry adopted | The operator's actual entry and real same-head receipts for both routes, per review-author.md "Operator handoff and activation evidence" | NOT RUN — blocked by operator adoption |
| C4 | Current author and readiness | A fresh `hataori-review-author` receipt for the C2 proof PR equal to its current head, branch and label, taken immediately before its ready/re-request | NOT RUN — blocked by C3 |
| C5 | Instruction-owner handoff | The current CI/docs owners release the exact hunks I1, I3, I4, I7 and I8 (and any other the cutover edits), recorded on #1318 | NOT RUN — no handoff recorded |
| C6 | External handoff | X1–X3 owners confirm a coordinated change; nothing private is copied into this repository | NOT RUN — blocked by C5 |

### Before the cutover PR merges

| # | Requirement | Evidence to record | Status |
| --- | --- | --- | --- |
| C7 | Cutover PR gates | Final-head applicable CI, the final-head independent Claude implementation review that #1249 requires (whatever the cutover PR's author; an ordinary Codex review does not satisfy it), the ordinary other-vendor review where it differs, separate authority/privacy review, every other explicit provider gate and the current-main own diff, all on the exact final head | NOT RUN — blocked by C1–C6 |

### After the cutover PR merges

The cutover is not operationally ready until these are recorded.

| # | Requirement | Evidence to record | Status |
| --- | --- | --- | --- |
| C8 | Merge and actual-main CI | Normal merge, the exact merge commit on main and its actual-main full CI | NOT RUN — blocked by C7 |
| C9 | First observations | One Codex-authored and one Claude-authored PR each receive exactly one ordinary review on the final head (T1, T2), with no duplicate (T7, T20) and no suppressed request (T21) | NOT RUN — blocked by C8 |
| C10 | Connector auto-review | The supervisor notifies the operator only after C8 and C9; the operator's change is recorded by the operator, not by the cutover PR | NOT RUN — blocked by C9 |

## Boundary

This cut owns only this file. It makes no runtime, test, workflow, embedded
instruction, configuration reference or protocol change. The parents'
acceptance criteria, recorded owner decisions, implementation order,
independent, provider and authority/privacy reviews, and merge and actual-main
gates remain. Executing any row requires its named gate to clear; preparing
this document authorizes none of it.
