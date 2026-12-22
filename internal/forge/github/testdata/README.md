# GitHub captures

Real GitHub REST API answers for the adapter's tests. Each JSON file holds the request, HTTP status, selected response headers and parsed response body.

The two lists come from urfave/cli with `per_page=5`; the issue list's two pages hold one issue among pull requests. The detail reads come from cli/cli (issue 15104 and pull request 14910). The ref checks are for a commit in urfave/cli. The requests are the adapter's own, except for the lists' page size, which the tests lower to 5.

The comparisons come from cli/cli: pull request 14910's merge commit with the trunk commit four commits after it, each way, with itself, and with a commit of the branch merged there, which does not contain it; and with a commit that does not exist.

The long conversation comes from golang/go pull request 51679, which has 384 comments: the pull request read as an issue, and the first page and the last two pages of its comments with `per_page=5`, the last page named by the first page's `Link` header.

They were taken unauthenticated and hold no token. The rate-limit answer's IP address was replaced with a documentation address.

Taken on 2026-11-23 with API version `2022-11-28`.

## How they were taken

```sh
python3 -I capture.py answers <dir>
python3 -I capture.py ratelimit <dir>
python3 -I capture.py compare <dir>
```

The comparisons were taken later the same day, with `compare`. The long conversation was taken on 2026-12-08, with:

```sh
python3 -I capture.py newest <dir>
```

## Captures by read

| Read | Captures |
|---|---|
| Issue list | `issues-page-1.json`, `issues-page-2.json` |
| Issue and comments | `issue.json`, `issue-comments.json` |
| Pull request list | `pulls.json` |
| Pull request | `pull.json`, `pull-reviews.json`, `pull-comments.json`, `pull-review-comments.json`, `pull-files.json`, `pull-check-runs.json`, `pull-status.json` |
| Ref checks | `ref-check-runs.json`, `ref-status.json` |
| Comparison of two commits | `compare-ahead.json`, `compare-behind.json`, `compare-identical.json`, `compare-diverged.json`, `compare-not-found.json` |
| Long conversation | `long-issue.json`, `long-comments-page-1.json`, `long-comments-page-76.json`, `long-comments-page-77.json` |
| Refusals | `not-found.json`, `rate-limited.json` |

## Repository permission projection

`permission.json` stores the sanitized public response projection supplied in
[#1254](https://github.com/yousan/hataori/issues/1254), captured on 2026-12-02
from `GET /repos/yousan/hataori/collaborators/yousan/permission`. Its body keeps
the permission facts verbatim, normalizes the login to `fixture-owner`, and
omits unrelated profile and ID fields. The request repository is normalized
to `fixture/repository`; the envelope is test metadata, not captured headers.
No credential or private-account capture is included.

Tests derive read/triage/write/maintain, missing, malformed and failure cases
from this projection and the existing text captures. These are generated
invariant cases, not live organization or custom-role captures. Missing
permission captures in older text fixtures now mean unverified authors,
including authors with MEMBER or COLLABORATOR association.

Contract: [Get repository permissions for a user](https://docs.github.com/en/rest/collaborators/collaborators#get-repository-permissions-for-a-user).
The legacy `permission` maps maintain to write and triage to read. The adapter
also requires the matching login, an understood write/maintain/admin role,
and explicit `user.permissions.push` capability; absent evidence and unknown
custom roles remain unprivileged. The existing scope's `trusted_authors`
remains an explicit alternative when verification is unavailable.
