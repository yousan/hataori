# Scoped trust withdrawal evidence

Issue #1177 implements the exact-record operation in
../../design/dashboard-trust-withdrawal.md.

All four images come from TestDashboardTrustWithdrawal: a disposable loopback test
instance with made-up owner, channel, repository and trust records. No production
data/configuration, real agent, provider, daemon or service is used.

Focused core/HTTP/store tests cover current owner/scopes/grants/restricted callers,
readonly/cross-person/cross-scope denial, invalid confirmation, stale/vanished
records, same-ID/content/timestamp ABA, field-update generations, storage refusal
with preserved record and actual removal through both exact read and the real
TrustedFiles launch reader. The other record and all workers are preserved.
Historical migration checks retain every original visible field and initialize
the generation. HTTP checks retain Origin, member exclusion and recent proof.

EN/JA committed-page tests cover no write from opening/preparation, explicit
confirmation, POST conflict, failed read-back, a still-present/replaced record,
recovery, 428/action-check/retry and narrow keyboard withdrawal. Success follows
only fresh absence; the other record remains. Pinned Node check/build and a second
byte-identical build, formatting/vet/diff checks are required. Compiling negative
controls and exact independent reviews are recorded in the PR.

No local full Go suite or tmux test is run. Full exact-head Linux/macOS and
actual-main CI remain mandatory. Main's pinned desktop companion cannot currently
compose regenerated dashboard assets without owner coordination; no pin, proof
or other owner branch change or waiver is included.
