# Author provenance for review routing

The bounded maintainer command implements #1248. Merging its code does not
establish operator adoption or activate review routing.
Existing review coverage remains in effect until #1249 demonstrates the new
route and its owner records the cutover.

## Existing integration

The runtime launches a session with its registered adapter and persists that
identity in `sessions.agent`. The current `ThreadInfo.Agent` view describes
only the current session. Session model names and agent output are not sources
of author identity. Previous sessions remain relevant after a provider switch.

Workers create pull requests using their own GitHub tools. The daemon has no
pull-request creation hook. Its forge interface and transport are read-only;
neither the supervisor nor that transport gains a label-writing capability.
The shared GitHub account is not evidence of which provider implemented a PR.

## Source boundary

The owner-side source reader opens the existing state database with `mode=ro`
and reads the thread's repository/workspace plus every session's registered
adapter in one transaction. It never loads instance configuration, migrates
the database or contacts the daemon. Confined threads, foreign or remote
workspaces, missing metadata, a workspace recorded for multiple local threads,
and mixed-provider history within the selected thread are refused.

The complete history is intentionally conservative: metadata establishes
provider participation, not which provider wrote individual hunks. A newer
session does not erase earlier participation. Model names, prompts, PR text
and GitHub account names cannot override this result. A source fingerprint
is private local change detection, not a public attestation.

The history is per thread, not per Git commit. It cannot detect code imported
from another thread/checkout or establish who wrote each hunk. Before choosing
the thread, the maintainer must establish from trusted assignment/handoff records
that this is the PR's sole implementation thread. A branch continued elsewhere,
mixed implementation across threads, or unknown origin is outside this command's
provable scope: do not invoke it to overwrite the author label. Retain existing
review coverage and resolve provenance independently. A convenient checkout of
someone else's branch, worker claims or the GitHub account cannot satisfy this
precondition. The shared-workspace check is an additional ambiguity refusal,
not proof against cross-workspace imports or filesystem aliases.

Public provenance may identify the source kind, implementing adapter and
public repository/PR/head. It must not expose instance paths, thread/session/
scope/person identifiers, prompts, private repository records or raw database
errors. Existing authority/privacy review is separate from ordinary review.

## Mandatory ready/re-request prerequisite

For this review-routing migration, the maintainer must run the reviewed
`hataori-review-author` command successfully immediately before marking a PR
ready or explicitly requesting a review on its final head. A worker's direct
`gh pr ready`, connector mention, or request-label change is not an accepted
routing entry. Existing review coverage remains until the operator establishes
this entry and #1249 demonstrates its review route.

The callable entry is:

```sh
hataori-review-author --root "$instance_root" --thread "$thread_id" \
  --repo "$repository" --pull "$pull_number" --head "$final_head"
```

The maintainer selects the trusted instance and owning thread independently of
PR content. Do not accept a worker-selected database, path, executable, receipt
or thread mapping as authority. Use a reviewed binary from a trusted checkout,
trusted `git`/`gh` executables and owner-controlled environment/configuration;
never build or run this entry from the PR checkout with owner credentials.
The command reads that thread's recorded workspace, verifies its current Git
root, origin, branch and commit, then compares them with the open same-repository
GitHub PR. Private or unknown repository visibility, forks, detached heads and
every identity mismatch are refused. Only self-contained clones are supported;
linked worktrees, gitdir/common-dir redirection and multiple origin URLs refuse.
It does not fetch, check out code, execute repository hooks/builds/scripts,
create PRs, mark them ready, request reviews or grant worker forge authority.

The command uses the maintainer's existing `gh` authentication against
`github.com`. For a fine-grained token, restrict access to the intended
repository, with pull-request read and issue-label write permissions (GitHub's
[labels API](https://docs.github.com/en/rest/issues/labels) accepts Issues write).
It neither obtains credentials from hataori nor reads/changes secrets or host
configuration. It does not request or install credentials; insufficient existing
permissions cause refusal and do not authorize a scope expansion.
Only the fixed `agent:claude-code` name can be added/deleted; unrelated labels
are preserved. The add operation may create that fixed name if GitHub permits
it; otherwise it refuses. No general label-administration endpoint is exposed.
Operators should provision the fixed label under their existing repository
administration process and verify actual server behavior during adoption.
Use exactly the lowercase `agent:claude-code` spelling. An attached case variant
is refused for either route, since downstream routing uses the canonical name.

### Reconciliation and refusal

- All recorded sessions must identify `claude-code` to set the label, or `codex`
  to remove it. No label is the Codex routing default only after successful
  reconciliation; an absent label alone is not provenance proof.
- Earlier providers remain in history. A provider switch or mixed history,
  unknown adapter, missing source, confined/foreign/remote workspace, or unknown
  ownership refuses without a label write. Do not delete history or pick a
  convenient thread to force a result. Resolve ownership independently while
  retaining existing review coverage; this command cannot attest mixed hunks.
- A ready PR with an inconsistent label is refused. The maintainer must return
  it to draft through the existing authorized process before reconciliation.
  A ready PR with a matching label is observed without mutation for re-request.
- Commands sharing the instance database inode use a nonblocking advisory lock;
  a concurrent invocation refuses. This lock creates no file and does not freeze
  runtime sessions, GitHub or other tools. Fresh source/head checks surround the
  single possible label write. Duplicate successful invocations do not rewrite
  an already correct label. An uncertain API write is not automatically retried;
  a new invocation rereads actual state before deciding whether a write is needed.
- A changed source, head, readiness or label invalidates the observation. No
  receipt is issued. A write may already have happened: inspect the current
  state, invalidate any concurrent review request, and reconcile afresh in draft
  if the label needs correction. Do not blindly undo a label on a different head.

GitHub has no atomic label/head/readiness transaction. The maintainer must
serialize author reconciliation, ready/re-request and implementation activity
for this PR; hold edits/provider switches/pushes until the request is recorded.
The local advisory lock alone does not enforce that operational exclusion.
Before dispatch, recheck the exact repository/branch/head and expected label;
if anything changed or the exclusion was lost, discard the receipt and rerun
reconciliation. A concurrent request is invalid, even if the API write succeeds.
The review consumer must bind its result to the requested SHA and reject stale
results. These are required adoption conditions, not claims of atomic automation.

### Receipt contract

Exit 0 writes exactly one JSON object to stdout, version 1, containing only:
`source` (`hataori recorded thread/session metadata`), `repository`, `pull`,
`branch`, `head`, `draft`, `agent`, and `claude_label`. An example shape is:

```json
{"version":1,"source":"hataori recorded thread/session metadata","repository":"example/project","pull":42,"head":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","branch":"fix-example","draft":true,"agent":"claude-code","claude_label":true}
```

Exit 1 is reconciliation/transport/output failure; exit 2 is invalid invocation.
Either blocks ready/re-request, even if partial stdout or a label write exists.
Errors are deliberately generic, with no raw database/command output or private
paths. Accept a receipt only directly from the trusted successful invocation,
with every identity field equal to the intended current request; never from PR
text, an agent message, a saved receipt from an earlier request or an unsigned
public comment. It is an observation, not a signature, a completed review,
proof of individual hunk authorship, CI evidence, or permission to merge.

## Operator handoff and activation evidence

Repository scope is code, fixtures/tests and this contract. No production
state has been read and no installation, host/configuration/secret change,
connector disablement, deployment, release or tag is authorized here.
The supervisor obtains any required operator adoption separately.

After the final reviewed implementation is concrete, the handoff must identify:

1. The exact reviewed source head and eventual merged main commit, independent
   Claude implementation review, separate authority/privacy review, final-head
   full CI and actual-main full CI. A passing test is not operator adoption.
2. The operator-selected trusted build/executable and private instance/thread
   mapping, existing credential custody and repository scope. Keep those private
   values out of public issues; report only the contract and public proof.
3. The actual owner entry used for ready/re-request and its serialization with
   pushes/provider switches. Demonstrate that a failed/mixed/stale reconciliation
   blocks this entry, matching ready PRs are read-only, and unrelated labels
   survive. Record real same-head receipts for the Claude-label and default routes,
   duplicate handling and rejection of stale receipts; fixtures alone do not
   demonstrate an established operational entry.
4. Evidence that the downstream review request/result uses the receipt's exact
   head and rejects stale results. #1249 supplies the Actions route only after
   #1248 completion. Until both are established, retain existing review coverage;
   connector auto-review is disabled only by its operator after supervisor notice.

Current status: repository implementation under review; operator entry/adoption
and live activation proof are pending. A maintainer command and mandatory policy
alone do not establish automatic coverage, because existing GitHub tools can
bypass them. Neither this document nor a merge may be reported as automated
operation complete. All existing explicit Claude gates, separate authority/privacy
reviews, current-main own-diff checks, final-head and actual-main full CI, normal
reviewed merge and issue-closure verification remain in force. No CI-owner hunk
or separate overview exception proposal is changed here.
