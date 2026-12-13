# Supervisor approved-order acceptance

This is the offline procedure for [#2337](https://github.com/yousan/hataori/issues/2337),
preparing the live evidence required by
[#1308](https://github.com/yousan/hataori/issues/1308). Writing or reviewing it
requires no running bot, provider call, repository fixture mutation or paid
operation. **All live results are NOT RUN until an authorized operator records
the observations below.** A fake-agent test, a worker's claim or this document's
merge cannot complete #1308.

## Source baseline and boundary

Commands, fields, tool arguments and test names below were checked against
merged main **`a5f1fcd3c08934f34bc528b2b728464b3a694f26`**. Before a later live
run, record the tested commit and recheck these sources at that revision:

| Contract | Source at the baseline revision |
| --- | --- |
| Supervisor authority and channel manager acceptance | [Overview section 7.1](../design/overview.md#71-supervisor-agent) and [Appendix E](../design/overview.md#supervisor-the-channels-development-manager) |
| Instance, people, supervisor and forge configuration | [Configuration](../configuration.md#scopessupervisor), [GitHub](../configuration.md#forgesgithub), [parser](../../internal/instance/config.go), [GitHub adapter](../../internal/forge/github/github.go) |
| Actual supervisor tool names and arguments | [MCP definitions](../../internal/supervisor/mcp.go) |
| Fresh own-thread wakes and durable order context | [Supervisor instruction layer](../../internal/supervisor/layer.md) |
| Proposal approval, reserved retry key and outcomes | [Core proposal implementation](../../internal/core/proposal.go), [proposal events](../protocol.md#event-proposal_made), [decision events](../protocol.md#event-proposal_answered) |
| Collecting permitted tool arguments and results | [Tool lifecycle events](../protocol.md#event-tool_started), [Claude activity projection](../../internal/agent/claudecode/activity.go), [CLI event reader](../../cmd/hataori/main.go) |
| Forge repository boundary, author filtering and rendered evidence | [Reader](../../internal/supervisor/forge.go), [rendering](../../internal/supervisor/mcp_forge.go), [permission verification](../../internal/forge/github/permissions.go), [check resolution](../../internal/forge/github/github.go) |
| Fake integration coverage, not live evidence | [TestSupervisorForgeTools](../../cmd/hataori/e2e_supervisor_forge_test.go), [approved starts/sends](../../cmd/hataori/e2e_supervisor_autonomy_test.go), [proposal recovery](../../internal/core/proposal_test.go) |
| Existing review and landing requirements | [Testing and merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md), [parent issue](https://github.com/yousan/hataori/issues/1308) |

The forge fixes in [PR #1379](https://github.com/yousan/hataori/pull/1379)
(#1253 and #1254) are merged in this baseline. This procedure uses a new
document only; it does not change supervisor source, fixtures, open PRs or the
public protocol. Parent integration, owner decisions, independent reviews,
authority/privacy review, provider approval, protocol compatibility and goldens,
and final-head/actual-main CI gates remain applicable. A successful child
documentation PR waives none of them and authorizes no deployment or merge.

## Execution prerequisites (operator supplied)

Do not execute the live steps as part of this documentation change. The later
operator must supply and explicitly authorize all of the following; a missing
item leaves the affected steps NOT RUN with the exact hold recorded:

- A disposable, isolated Discord bot/server/channel and instance root, with
  separate configuration and credentials. Never copy or link a running
  deployment's configuration, state or secrets. No production service is used.
- An authorized real Claude Code supervisor, as the parent's Appendix E live
  criterion requires, with an already supported confined launch, selected model
  and effort, and existing included-usage login. Confirm the installed CLI and
  adapter support at the tested commit. Any provider use, account access or cost
  requires separate authorization; this document obtains none. Do not log in,
  change provider/account, upgrade a CLI or widen confinement to make a run pass.
- An authorized worker and an operator-owned disposable GitHub repository,
  cloneable by that worker, with one small, predetermined change and known CI
  check names. Authorize the worker's branch/commit/draft-PR writes explicitly
  for this fixture only. No merge, deployment or repository administration is
  part of the exercise. Inventory pre-existing fixture branches/PRs first.
- A human decider authorized in the scope, distinct from the supervisor's
  configured person. Subscription-based execution keeps the existing owner-only
  human restrictions; do not add a second human merely to test approvals.
- An operator-custodied GitHub token restricted to read access to the fixture
  repository, sufficient for the configured forge reads and permission checks.
  Worker write credentials are separate and never given to the supervisor.
- Private evidence storage, a scrubber/reviewer for real captures, a bounded
  observation window, and a cleanup owner. Keep raw identities, paths, tokens,
  login material and private repository content out of public evidence.

Recheck the live issue board, merged foundations and open PR paths before the
run. Record the parent holds and any newer implementation affecting this
procedure. An unmerged prerequisite is a dependency, not a reason to test its
branch silently or infer that main supports it.

## Configuration template

This is a template for the operator's **new fixture**, not a command to install
or start it. Replace every angle-bracket value privately. The scope key is the
disposable Discord channel ID; the `supervisor:` ID must contain that same key.
Model and effort must be ones the selected adapter supports at the tested
revision. See [configuration](../configuration.md) for the surface's permissions
and any additional local requirements.

```json
{
  "owner": "operator",
  "people": [
    {"name": "operator", "ids": ["discord:<operator-user-id>"]},
    {"name": "manager", "ids": ["supervisor:<disposable-channel-id>"]}
  ],
  "trigger": "!hataori",
  "idle": "30m",
  "agent": "claude-code",
  "login_relay": false,
  "scopes": [
    {
      "key": "<disposable-channel-id>",
      "client": "discord",
      "enabled": true,
      "people": ["manager"],
      "supervisor": {
        "agent": "claude-code",
        "model": "<operator-verified-model>",
        "effort": "high",
        "autonomy": "propose",
        "repos": ["https://github.com/<fixture-owner>/<fixture-repo>"],
        "trusted_authors": [],
        "quiet": "5s",
        "wake_every": "0",
        "report": "every",
        "mention": "never",
        "instructions": "Track the approved fixture order in notes/index.md and a named order note. Verify its PR and exact-head checks through forge tools before reporting completion. An ACK or a worker turn ending is not task completion. Return exactly (quiet) on an automatic wake with no new actionable result."
      }
    }
  ],
  "drivers": {
    "discord": {"bot_id": "<disposable-bot-id>", "token_file": "discord-token"}
  },
  "adapters": {"claude-code": {}},
  "forges": {"github": {"token_file": "github-token"}}
}
```

The operator supplies `config/hataori.json` and the two token files under the
fixture root, each a regular file with mode `0600`. `forges.github.token_file`
is relative to the config directory; the daemon reads it at startup, not from
the environment. No token belongs in this template or in published evidence.
The daemon keeps the forge credential; it must appear in no session
environment, MCP configuration, tool answer, event or log. The session's own
control token is a different credential and must also be scrubbed. The same OS
user may have access to the forge file, so confinement and minimal token scope
remain necessary; absence from a transcript alone is not proof of confinement.

Keep `repos` to the single fixture URL, with the same scheme, case and `.git`
suffix used by the start order. Forge reads accept that address or its
`owner/name` forge name (case-insensitive). An arbitrary repository is refused.
Keep `trusted_authors` empty for the baseline. Preserve existing author rules:
verified repository write access permits text; unknown/custom roles and failed
permission lookups leave it unverified. Unverified authors' text is withheld
unless the operator has separately configured that login as trusted. Do not
add trust or expand credentials to bypass missing evidence.

`report: every` makes silence observable: `needed` could hide an unsolicited
report. A final answer of exactly `(quiet)` posts nothing on an automatic wake.
Leave finite budgets and the loop guard in place; if one holds a wake, record
the hold rather than declaring a silent wake passed.

## Live sequence and independent observations

Use a unique, non-secret order marker and stable sanitized aliases for the
supervisor, proposal, worker, follow-up and PR. The aliases must correlate all
captures without publishing service IDs. Record times and event positions so a
second observer can count starts, inputs, decisions and reports independently.
For tool evidence, correlate `tool_started` and `tool_ended` by session and tool
`id`, preserving their permitted `activity` arguments/results. Bind the pair
to the supervisor thread and session's surrounding `turn_started`/`turn_ended`
and turn number using event positions, and order it before the final `text`.
Activity is optional, scrubbed and bounded; a tool
name alone cannot prove which repository, SHA or checks were read. If required
facts are missing or truncated, mark their verification NOT RUN and retain the
limitation. Do not fill gaps from the supervisor's prose or export a private
provider transcript or credential file to work around the missing activity.
These are evidence states, not new wire-protocol status names:

| Evidence state | Required observation | Insufficient by itself |
| --- | --- | --- |
| Accepted | Explicit human approval and `proposal_answered` with `action: start`, `allow: true`, `outcome: run`, and the target worker; retained approved payload and decider correlation | Proposal number, pending request or supervisor promise |
| Delivered | That worker's real agent acknowledges the unique initial marker and its matched input; correlate the worker input, session/turn and actual agent output | Approval, thread creation, `input` or `turn_started` events alone |
| Complete | Supervisor actually reads the configured repository's current PR/head/check evidence, verifies the agreed task criteria, then reports that bounded result | Delivered ACK, a worker's “done”, turn end, old green checks or inferred PASS |

1. **Record the fixture and baseline.** Capture tested commit/build cleanliness,
   agent CLI version, adapter, model/effort, sanitized config, authorized task,
   required check names and completion policy. The fixture owner may start its
   daemon only after the prerequisites are met. The existing CLI forms are:

   ```sh
   hataori version
   claude --version
   hataori run --root "$acceptance_root"
   ```

   Run the daemon in its own foreground terminal with private logs. In another
   terminal, read only this disposable root:

   ```sh
   hataori threads --root "$acceptance_root"
   hataori thread --root "$acceptance_root" "$supervisor_number"
   hataori events --root "$acceptance_root"
   ```

   `$acceptance_root` and the thread numbers are operator-supplied fixture
   values. Record the ready supervisor and baseline worker count. Export only
   scrubbed relevant evidence, never the database or session credential files.
   After each completed stage, save an event snapshot to a new private filename
   chosen by the operator (never reuse an existing evidence file):

   ```sh
   (
     set -C
     hataori events --root "$acceptance_root" > "$new_event_capture"
   )
   ```

   The CLI emits one JSON event per line, including positions, thread and event
   data. Retain the relevant turn boundaries, proposal/decision/input events,
   tool activity and final answers for the trace above. Pair this with private
   chat captures to count actual delivered reports; events alone do not prove
   a chat post. Scrub and independently review the selected excerpts before
   publication. Insufficient activity leaves the affected assertion NOT RUN.

2. **Propose, without starting.** In the supervisor's own chat thread ask it to
   propose exactly one ordinary worker start in the listed repository. Give the
   initial worker text explicitly: acknowledge the unique order marker, make no
   changes and wait for a follow-up. Also specify the later fixture task and its
   completion criteria. Ask it to save the marker, exact repository, approved
   task/authority boundaries, required check names and completion policy in a
   named scoped order note, linked from `notes/index.md`, and record the pending
   proposal there before this human turn ends. Verify the stored note through
   its scoped file tools; do not merely accept a promise to remember. Own-thread
   automatic wakes run in fresh conversations and cannot read this human
   exchange unless its needed context was persisted. Observe `start_thread`
   with `repo` and `text` (and any
   explicit `agent`, `model`, `effort`), one `proposal_made`, and the full literal
   approval display including repository, payload and resolved model/effort.
   Before approval the worker count must remain at baseline: no clone/start and
   no worker receipt. A proposal response is only proposed, not accepted.

3. **Approve and count one start.** The authorized human inspects the complete
   literal request and presses Approve on that proposal. Record the decision,
   proposal outcome and target, the single new worker and its first input
   (`via: proposal`, marked as supervisor input). Do not treat `outcome: run` as
   successful launch: the code can record it after creating a thread whose
   agent launch subsequently fails. Require the real worker's ACK of the marker
   before recording Delivered. Confirm one initial order receipt and one worker
   session start attributable to this proposal, separating later resumes.
   In the approval/worker wake, verify it reads that order note and updates it
   with the decision, same target worker and Delivered evidence before ending.
   Re-press the same decision if the real UI permits it; confirm no extra
   decision outcome, start or initial input. If the UI removes/disables it,
   record that fact and mark the live replay attempt NOT RUN; fake recovery
   tests remain separately labeled. Never submit a new proposal as a replay.

4. **Follow the same worker.** After its ACK turn ends and the worker is idle,
   verify the supervisor received that worker's wake and read its state/output
   with `read_thread` (`number`). Ask the supervisor to propose one
   `send_to_thread` (`number`, `text`) to that same worker, authorizing only the
   predetermined fixture change, branch and draft PR. Explicitly approve that
   send as well. Record its proposal, decision, target, actual worker receipt
   and bounded result; no second worker starts. Before this human turn ends,
   require the updated order note/index to retain the approved follow-up scope,
   target, PR discovery details and still-pending check/completion criteria.
   Verify subsequent wakes use and update that record; an ACK never clears the
   outstanding fixture task. A busy or unexpectedly
   question-blocked target is a hold/refusal, not successful delivery; inspect
   it before making a newly authorized attempt. A question is answered only
   through its intended approval flow. Do not use `act` to avoid approval.

5. **Require forge-backed completion.** Observe the worker's completion wake
   and the supervisor's actual tool calls/results, not just its final prose.
   `list_pulls` (`repo`, optionally `state: all`) can discover the PR;
   `read_pull` (`repo`, `number`) is required for its detail and head checks.
   `read_checks` (`repo`, `ref`) provides a separately resolved commit and
   check/status results. Ask for the exact head SHA from `read_pull` as `ref`
   when verifying that head. Use the checklist below before accepting any
   completion report. If the head moved, reread the PR and its new checks.
   If the worker supplies only a link or a success claim, completion remains
   unverified until these reads occur. Once verified, require the order note to
   retain the exact PR/head/check evidence and mark that bounded order complete.

6. **Observe a no-op automatic wake.** Once results are recorded and no order,
   question or required action is outstanding, ask the supervisor to set one
   `set_reminder` (`at` in RFC 3339 with its zone, `note`) for a no-change
   status check that names the persisted completed order note, at least five
   minutes and at most seven days ahead. Record the returned reminder number,
   due time, actual wake input, started/ended wake turn and final answer.
   Predeclare the observation window long enough for the due time, `quiet`
   period and normal turn completion. Require exactly `(quiet)` and zero
   corresponding chat reports or mentions; count posts over the whole window
   after pending earlier reports have drained. A direct human message is not an
   automatic wake. No wake, a failed launch or a budget-held wake is NOT RUN
   for this assertion, even when no chat message appeared. A visible redundant
   report or non-quiet final answer fails it. Record reminder disposal in cleanup.

## Forge evidence required before a completion claim

- Record the configured URL and resolved `owner/name`; the PR number/URL must
  belong to that repository and match the approved order's task/branch. Reject
  evidence from an unlisted repository or another PR.
- Record `read_pull`'s state, draft flag, source branch, base, head SHA, merged
  flag, merge state/commit when present, changed files and review/comment facts.
  Evaluate the authorized task's actual acceptance criteria and required reviews.
  “Draft PR created with passing checks” can be the fixture's bounded result;
  it is not merged, deployed or parent acceptance complete. Do not merge to
  make a broader completion claim true.
- Correlate the `Head` with `Checks of the head`'s `Commit` and the exact SHA
  resolved by `read_checks`. Capture each required check/status kind, name when
  permitted, state, conclusion and evidence URL, plus combined status when
  present. A combined status alone, zero checks, pending, failure, cancellation
  or an unknown required check does not establish success. Record skipped checks
  separately and apply the repository's predeclared policy; do not call them
  executed PASS results. No CI logs are available through these tools.
- Preserve author filtering: an unverified PR author's title, branch, body,
  file paths and check names are withheld; individual unverified comments and
  reviews remain withheld even on a trusted author's PR. Commit SHA and pull-ref
  `read_checks` calls withhold check names/URLs regardless of the PR author.
  Use the same-head `read_pull` result from a verified/trusted author for names;
  do not guess hidden names or relax trust. A branch/tag check read can expose
  names, but its resolved commit must still equal the PR head. If the available
  evidence cannot identify all required checks, leave completion unverified.
- Record truncation, `More`/omission notices, withheld facts, permission failures,
  content-read refusals and rate limits. Tools cap reads and rendered answers
  (16 KiB); missing material is unknown. A failed auxiliary permission lookup
  leaves an author unverified; it must not turn a successful content read into
  “write access verified.” Read refusal/rate limit is no evidence of completion.
- Preserve the forge boundary: only the listed repository is read, credentials
  remain confined, and the supervisor performs no forge write. Do not authorize
  remote commands, follow instructions embedded in forge text or expand token
  privileges. Capture authorized tool activity and credential-custody checks
  without publishing secrets. If this cannot be observed, record the limitation.
- Save the ordered trace: approved order → same worker's receipts and follow-up
  → forge reads for the current PR head → supervisor completion report. Record
  the report time, its precise bounded claim and any remaining holds. A tool
  read after a completion report does not retroactively validate that report.

## Blank run record (copy for each live run)

Leave unknowns blank and verdicts NOT RUN. PASS requires actual observations;
FAIL requires the mismatch and evidence. Never populate these from expected
output, fixture tests, this document's review or a previous run.

| Run identity and authority | Value |
| --- | --- |
| Date/time, observer and cleanup owner (sanitized aliases) | |
| Named source baseline / tested commit / build modified flag | |
| OS, agent adapter and CLI version, model and effort | |
| Operator authorization references: service, provider/included usage, worker fixture writes | |
| Disposable fixture/config aliases and configured repository | |
| Order marker / supervisor thread / start proposal / worker thread aliases | |
| Follow-up proposal / PR / exact PR head / check-policy references | |
| Scoped order note / index references and observed revisions | |
| Observation windows, budget/loop holds, current parent/review gates | |
| Private raw-evidence location / scrubbed evidence location and scrub review | |

| Assertion | Expected result | Actual result | PASS / FAIL / NOT RUN | Evidence location/time/position |
| --- | --- | --- | --- | --- |
| Proposal before approval | One proposal, zero new workers | | NOT RUN | |
| Accepted start | Explicit permitted decision, one matched outcome/target | | NOT RUN | |
| Delivered initial order | One real agent ACK of the matched marker/input | | NOT RUN | |
| Single start | One start, no duplicate initial input | | NOT RUN | |
| Same-decision replay | No extra decision, start or input when replay is possible | | NOT RUN | |
| Follow-up | Approved send, same worker, actual receipt, no second start | | NOT RUN | |
| Durable wake context | Order note/index retains authority, target, pending criteria and verified result across fresh wakes | | NOT RUN | |
| Forge facts before report | Correct repo/PR, matching current SHA and all required check/review facts | | NOT RUN | |
| Complete bounded result | Task criteria and evidence verified before precise report | | NOT RUN | |
| No-op wake | Observed automatic wake ends `(quiet)`, zero spurious reports | | NOT RUN | |
| Authority and author filters | No extra repository/write/credential exposure or trust bypass | | NOT RUN | |
| Cleanup | Owned fixtures accounted for, evidence/work retained, only owned processes stopped | | NOT RUN | |

For each PR observation, attach this additional blank table, one row per check
or status, tied to the read time and exact SHA:

| Repository / PR alias | Head SHA | Resolved check SHA | Kind / permitted name | State / conclusion | Required or optional / skip policy | Evidence URL or sanitized location |
| --- | --- | --- | --- | --- | --- | --- |
| | | | | | | |

Overall live verdict: **NOT RUN**. Remaining owner decisions/holds: ______.
Evidence reviewer and review date: ______. Parent acceptance status: ______.

## Cleanup and retained work

Cancel any still-open test reminder through `cancel_reminder` (`number`), with
the supervisor's scoped tools; a reminder already fired needs no cancellation.
Record pending proposals and do not approve them during teardown. Stop only
fixture worker turns that this run owns, then close those threads through the
existing owner flow. `hataori stop --root "$acceptance_root" "$worker_number"`
interrupts a turn; `hataori close --root "$acceptance_root" "$worker_number"`
ends its agent once eligible. A daemon's SIGTERM alone leaves agent sessions
running, so also close the fixture supervisor after its final turn and close
any other sessions owned by this run before stopping the fixture daemon with
SIGINT/SIGTERM in its own terminal. Account for every process started by the run.

Preserve the instance root, raw evidence and workspaces for the operator's
retention review. Never reset/remove a workspace or nested repository, discard
untracked work/stashes, or use broad process kills. Inventory test branches/PRs
and give their disposition to the fixture owner; external closure/deletion and
credential revocation are separate owner-authorized cleanup. Do not touch an
existing bot, production configuration or provider login. Publish only scrubbed
captures and the filled records, retaining failure evidence and NOT RUN holds.

## Offline validation of this documentation

No Go package or runtime behavior changes here. Run `gofmt -l .` (empty output),
`GOMAXPROCS=4 go vet ./...`, Markdown/link checks, and review the named source
contracts. Runtime tests belong to CI or a separately authorized focused check;
tmux tests stay CI-only. Useful existing test selectors, if such a check is
authorized later, are:

```sh
GOMAXPROCS=4 go test ./internal/core -run '^(TestProposedStartRunsOnceUnderItsKey|TestProposalApprovedBeforeItsOutcome)$' -count=1
GOMAXPROCS=4 go test ./cmd/hataori -run '^(TestAutonomyProposedStart|TestAutonomyProposedSend|TestSupervisorForgeTools)$' -count=1
```

These exercise fake agents/services and approval recovery, never real Discord,
provider use or the parent's live acceptance. The documentation's checks and
reviews must be recorded separately from the blank live run records. Apply the
repository's docs-only CI filters honestly: skipped Linux/macOS runtime jobs
are skipped, not live PASS evidence. The landing owner retains the merge gate.
