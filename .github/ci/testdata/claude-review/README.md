# claude-review captures

Real service output for `claude_review.py`, captured on 2026-12-09.

GitHub REST API responses, each kept to the fields the script or its tests
read:

```sh
PULL='{number, state, draft, merged, head: {sha: .head.sha, ref: .head.ref, repo: (.head.repo | if . == null then null else {full_name} end)}, base: {sha: .base.sha, ref: .base.ref, repo: {full_name: .base.repo.full_name}}, labels: [.labels[] | {name}]}'
gh api repos/OWNER/REPO/pulls/N --jq "$PULL"                                  # pull-*.json
gh api "repos/OWNER/REPO/commits/SHA/status?per_page=100" \
  --jq '{state, sha, total_count, statuses: [.statuses[] | {context, state, description, created_at, updated_at}]}'   # status-*.json
```

- `pull-2175.json`: open, ready, no labels (this repository).
- `pull-2126.json`: open, ready, `agent:claude-code` attached.
- `pull-2136.json`: open draft.
- `pull-1544.json`: merged.
- `pull-cli-15251.json`: cli/cli, open, head in a fork.
- `status-pull-2175.json`: a head with no statuses.
- `status-kubernetes-*.json`: kubernetes/kubernetes heads with success,
  pending and failure statuses. No repository has `hataori/claude-review`
  statuses before this workflow first runs, so the tests read these real
  contexts under that name (`WithContext`).

Claude Code structured output, from the review job's schema run locally on a
small diff with no tools:

```sh
claude -p --no-session-persistence --tools "" --output-format json \
  --json-schema "$SCHEMA" "$PROMPT_AND_DIFF" | jq -c .structured_output   # structured-*.json
```

`$SCHEMA` is the `--json-schema` in `.github/workflows/claude-review.yml`.
`claude-code-action` sets its `structured_output` output to this same value
serialized as JSON.
