# main-diff-base captures

Real GitHub REST API responses for `main_diff_base.py`, captured from this
repository on 2026-12-08. They record CI run 47625075855 on `f18bc4d4`, a
docs-only `main` push whose CI skipped every suite after the runs of the 17
merges before it were cancelled (#1951).

Each payload keeps only the fields the script or its tests read:

```sh
RUN='{id, name, head_branch, head_sha, path, run_attempt, event, status, conclusion, workflow_id, created_at, updated_at}'
gh api repos/OWNER/REPO/actions/runs/RUN_ID --jq "$RUN"                     # *-run-*.json
gh api "repos/OWNER/REPO/actions/workflows/WORKFLOW_ID/runs?branch=main&event=push&status=STATUS&per_page=100&exclude_pull_requests=true&created=2026-12-06T00:00:00Z..2026-12-06T12:00:00Z" \
  --jq "{total_count, workflow_runs: [.workflow_runs[] | $RUN]}"             # *-runs-STATUS.json
gh api "repos/OWNER/REPO/compare/BASE...HEAD?per_page=1" \
  --jq '{status, ahead_by, behind_by, total_commits}'                       # compare-*.json
git diff --name-only --no-renames BASE HEAD                                 # range-BASE-HEAD.txt
```

The `created` window only bounds the capture; the script requests the newest
page. The runs listings include runs created after the run under test, as a
live listing would.
