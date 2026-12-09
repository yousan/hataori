# Isolated Claude review

`.github/workflows/claude-review.yml` runs the ordinary independent review of a
pull request that Claude did not author, with a pinned
`anthropics/claude-code-action` and the repository's existing
`CLAUDE_CODE_OAUTH_TOKEN` (#1317). A Claude-authored pull request
(`agent:claude-code`, see [review-author.md](review-author.md)) is reviewed by
Codex instead; this workflow skips it.

Merging the workflow does not cut review routing over. Existing review
coverage stays in effect until the cutover (#1318) records it.

## When it runs

Only on two `pull_request` events, after the maintainer's
[ready/re-request prerequisite](review-author.md#mandatory-readyre-request-prerequisite):

- **ready**: a pull request is marked ready for review;
- **re-request**: someone with write access adds the `review:claude-request`
  label. The workflow removes the label, so adding it again is a new request.

It never runs on pushes, comments, mentions or `pull_request_target`. A push
after the review does not start a new one: request a review of the new head
with the label.

Each run reviews the exact head the event named. It refuses, with a failed
`decide` job that says why, when the pull request is closed, a draft, from a
fork, has a different head now, or the secret is missing. It skips a head
that already has a delivered or running review, and the ready event of a
Claude-authored pull request.

## The record

The status `hataori/claude-review` on the head commit records the review:

| State | Meaning |
| --- | --- |
| pending | a review of this head is running |
| success | a review of this exact head was delivered; the review comment, marked `<!-- hataori/claude-review head=SHA -->`, holds its verdict and findings |
| failure | no review counts for this head; only `review:claude-request` retries |

A result for a head that moved, became a draft, closed or gained
`agent:claude-code` during the review is recorded as a stale failure and
posts no comment. A pending status older than two hours counts as failed.

A failed run is a failure, never a quota classification. Falling back to
another reviewer needs established exhaustion of the Claude quota and that
route's own authority and provider gates; it is not part of this workflow.

## Isolation

- `decide` and `record` run `.github/ci/claude_review.py` from the base
  commit, hold no Claude credential and never check the head out.
- Only the `review` job holds the credential. Its GitHub token is read-only.
  It checks the head out without persisted credentials, deletes symbolic
  links, writes the diff to `.hataori-review/`, and gives Claude only `Read`,
  `Grep` and `Glob` inside the checkout, without `.git`, project settings or
  MCP servers. The action restores `AGENTS.md`, `CLAUDE.md` and `.claude/`
  from the base branch.
- Claude returns a fixed JSON schema; `record` validates it before posting.

`.github/ci/test_claude_review.py` tests these rules and the workflow's
guards; each test that checks a guard has a control showing it fails without
it.
