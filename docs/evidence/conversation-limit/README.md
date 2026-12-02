# Conversation concurrency evidence

Issue #1176 implements only the contract in
../../design/dashboard-conversation-limit.md.

The four PNGs are EN/JA before/after views from
TestDashboardConversationLimitSettings: a disposable loopback test instance with
made-up account, channel and cap values. No production data, provider, daemon,
service or real agent is used.

Focused core tests exercise owner/scopes/grants/restricted callers, invalid,
unconfirmed and stale saves, exact read-back, advancing same-value revision,
source/owner change, unsupported unconfigured scope and actual existing scheduler
admission. Raising frees queued input; lowering retains running turns and queued
input; configured policy remains unchanged. Existing places regressions also pass.
Actual in-process HTTP checks include Origin, member exclusion, recent proof and
storage errors without details. Store upgrade preserves existing names.

EN/JA built-page checks exercise zero writes from opening/reading/selecting,
explicit confirmation, successful read-back, POST conflict, mismatched committed
version, failed read-back, recovery and narrow keyboard save. Pinned Node checks,
committed build, byte-identical rebuild, gofmt, vet and diff checks are required.
Disposable compiling negative controls and exact independent review/CI receipts
are recorded in the PR. No local full Go or tmux suite is run. Main-only desktop
composition remains blocking until its owner coordinates the pinned build.
