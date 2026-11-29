# Settings, readable Overview and recorded Work status

Implementation evidence for #1170 under #1167, following merged #1169.
This is a synthetic browser fixture, not production data, a provider transcript,
operator rollout, or acceptance of a deployed screen.

Read [the complete API inventory](api-inventory.md) and
[exact source/owner reconciliation](ownership.md). Missing administrator writes
are separate, unclaimed #1174–#1177. This change adds no server operation.

The existing personal choices apply immediately. Read-back distinguishes a
kept browser preference from a page-only change when storage is unavailable.
Language links deliberately reload through the existing `?lang` mechanism.
Account passkeys retain the original own-person and fresh-proof ceremonies;
trusted-file reads retain server scope checks. Original account/trust actions are
only offered after the existing list read succeeds; refused availability has a
real retry and each operation still rechecks server authority. Unsupported notification/admin
editors are explanatory text, with no inert save buttons or fabricated result.
Existing independently owned access decisions stay in the global status bar.

Overview uses the existing current/all policy, with state/attention filters,
counts from the identical effective projection, explicit history and optional
technical columns. State, title, recorded output and update age have priority;
headings remain horizontal and the table can scroll on narrow screens.
Work retains the original state header, shows requests as last read and output
as recorded (possibly from an earlier turn), and folds only adjacent tool
entries. Expansion preserves original details. History has an explicit load
button and preserves an expanded semantic entry's scroll anchor across pages.
No task or next action is inferred from a tool name. Unmatched tool starts say
that no completion is recorded, rather than claiming they are still running.

## Synthetic comparisons

Before images serve main c6f9d64b with the same six synthetic thread identities,
permission/refusal fixtures and recorded thread-2 output. A disposable test
source overlay captures the existing views only; it is not a test pass for the
new acceptance. After images come from the committed focused interaction test.
All names, scopes, accounts, tools and responses are invented component fixtures.

| View | Before | After |
| --- | --- | --- |
| Japanese personal settings, light | [before](before/before-personal-ja.png) | [after](after/settings-personal-ja.png) |
| English personal settings, light | [before](before/before-personal-en.png) | [after](after/settings-personal-en.png) |
| Japanese Overview, light | [before](before/before-overview-ja.png) | [after](after/settings-overview-ja.png) |
| English Overview, light | [before](before/before-overview-en.png) | [after](after/settings-overview-en.png) |
| Japanese narrow settings, dark | [before](before/before-narrow-ja.png) | [after](after/settings-narrow-ja.png) |
| English narrow settings, dark | [before](before/before-narrow-en.png) | [after](after/settings-narrow-en.png) |
| Japanese Work | [before, dark](before/before-work-ja.png) | [after, light](after/settings-work-ja.png) |
| English Work | [before, dark](before/before-work-en.png) | [after, light](after/settings-work-en.png) |

Also: [Japanese narrow Overview](after/settings-overview-narrow-ja.png),
[English narrow Overview](after/settings-overview-narrow-en.png),
[Japanese observed usage](after/settings-admin-ja.png),
[English observed usage](after/settings-admin-en.png).

## Reproduction and limits

Pinned Node 24.22.1: `npm ci --ignore-scripts`, `npm run check`, `npm run build`
in `web/`. The generated embedded page is committed and a second build must
reproduce it. The original implementation uses no new dependencies.

Serial Linux synthetic browser verification:

```sh
GOMAXPROCS=1 go test -p 1 -parallel 1 ./cmd/hataori \
  -run '^(TestDashboardSettingsOverview|TestDashboardApplicationNavigation|TestDashboardChannelSelector)$' -count=1
```

`TestDashboardSettingsOverview` checks actual personal changes/storage refusal,
real language navigation/reload, account identity, original passkey list and
refused/successful deletion, trust-list refusal, uneditable admin observations,
availability refusal/retry, stale usage time, current/history/state/count consistency, technical columns,
keyboard row/expansion/navigation, narrow layouts and bounded folded-history
reads with precise expanded-entry scroll retention. Only the two deliberate
synthetic passkey DELETEs may mutate the fixture; no worker/runtime write occurs.

`TestSettingsKeepOwnPasskeysAndFreshRegistrationProof` exercises the unchanged
real server handler in-process: no proof, another session's proof and expired
proof refuse; own fresh proof succeeds; other people's keys are neither listed
nor removed; member settings reads/actions retain current scoped/owner refusals.
Existing channel-presentation/member/session/importer regressions remain required.
No daemon, live authenticator, host service or provider is exercised locally.

Disposable UI removals and authority overlays must fail the corresponding
assertions (core columns, state projection, storage truthfulness, recorded
output, folding, expanded history anchor, action availability, recorded-only tool wording, account actions; session-bound/fresh
proof and own-person key list/removal). Original sources/build stay unchanged.
A compiler failure is not accepted as behavioral negative evidence.

Existing hosted conversation/table/passkey/narrow tests are adapted to the
intentional category/optional-column/folded-list contract, retaining their
value, exact-event, refusal, markup, scroll and operation assertions. They are
not run locally when they require daemon/tmux/runtime fixtures. Full ready-head
Linux/macOS and exact actual merge-main CI, plus independent implementation and
separate privacy reviews, remain mandatory. Draft CI is development feedback.
Merge, operator rollout and actual-screen verification are separate stages.

Final local verification: 195 pinned web checks passed, zero failures/skips;
embedded build reproduced byte-for-byte. The combined EN/JA synthetic browser
run passed in 15.455s; focused in-process authority/session/member regressions
passed in 1.187s. Formatting, vet and diff checks passed. Nine UI removal
controls and four authority guard removals fail their intended behavioral
assertions; the earlier own-list mutant's unused-variable compile failure was
not counted and was replaced by a compiling boundary removal that fails the
own-person assertion. Earlier initial history tests found a changing header
height and prompted the retained exact-position regression and fix.
