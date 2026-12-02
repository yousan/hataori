# Public PR binding capture

`pull-1251.json` is a projection of the public GitHub REST response for
`GET /repos/yousan/hataori/pulls/1251`, captured on 2026-12-02. It retains only
number, state, draft, head SHA/ref/repository/visibility, base ref/repository/visibility and label
names. No response bodies, account identities or credentials are retained.

Tests decode this capture unchanged first. Invalid/future scenarios are
explicit mutations of the decoded capture, not invented external captures.
