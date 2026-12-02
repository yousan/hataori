# Public PR binding capture

`pull-1251.json` is a projection of the public GitHub REST response for
`GET /repos/yousan/hataori/pulls/1251`, captured on 2026-12-02. It retains only
number, state, draft, head SHA/ref/repository/visibility, base ref/repository/visibility and label
names. No PR bodies, user objects, numeric user identifiers or credentials are retained.

`pull-cli-15207.json` is a smaller projection (number, state, draft and labels) of public
`GET /repos/cli/cli/pulls/15207`, captured on 2026-12-02. Its nonempty labels
exercise the actual `labels[].name` payload shape. It is parser evidence only,
not a provenance fixture for this repository or an accepted routing target.

Tests decode this capture unchanged first. Invalid/future scenarios are
explicit mutations of the decoded capture, not invented external captures.
Neither capture demonstrates an actual author-label write or live operator
entry; those remain adoption evidence. The first capture's head is the earlier
public PR head observed at capture time, not a final-head review claim.
