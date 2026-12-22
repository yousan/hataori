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
| Japanese personal settings, light | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-personal-ja.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-personal-ja.png) |
| English personal settings, light | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-personal-en.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-personal-en.png) |
| Japanese Overview, light | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-overview-ja.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-overview-ja.png) |
| English Overview, light | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-overview-en.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-overview-en.png) |
| Japanese narrow settings, dark | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-narrow-ja.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-narrow-ja.png) |
| English narrow settings, dark | [before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-narrow-en.png) | [after](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-narrow-en.png) |
| Japanese Work | [before, dark](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-work-ja.png) | [after, light](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-work-ja.png) |
| English Work | [before, dark](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/before/before-work-en.png) | [after, light](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-work-en.png) |

Also: [Japanese narrow Overview](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-overview-narrow-ja.png),
[English narrow Overview](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-overview-narrow-en.png),
[Japanese observed usage](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-admin-ja.png),
[English observed usage](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-settings/after/settings-admin-en.png).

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

Initial H6c34 local verification: 195 pinned web checks passed, zero failures/skips;
embedded build reproduced byte-for-byte. The combined EN/JA synthetic browser
run passed in 15.455s; focused in-process authority/session/member regressions
passed in 1.187s. Formatting, vet and diff checks passed. Nine UI removal
controls and four authority guard removals fail their intended behavioral
assertions; the earlier own-list mutant's unused-variable compile failure was
not counted and was replaced by a compiling boundary removal that fails the
own-person assertion. Earlier initial history tests found a changing header
height and prompted the retained exact-position regression and fix.


## Review and ready-head CI correction

H6c34aac0 is not accepted. The two independent exact-head source reviews and
the current automated thread were read. The implementation review found nested
detail remounting and cross-thread request attribution; the separate privacy
review found a native/unknown account-method label guessed as a sign-in link.
The supervisor additionally identified stale account data after the existing
addPasskey fallback adopts a session. All four findings are addressed here:

- Reconcile execution group keys through shared recorded entry positions.
  Uncontrolled outer and inner details retain their actual DOM and focus when
  earlier history extends the group. The original Line component is unchanged.
- Keep cached requests with their thread ID; a reused narrow pane cannot expose
  another thread's requests while its own read is pending or refused.
- Subscribe the account read to the existing proof/session observer, with
  cleanup and latest-read ordering. Keep the mounted dialog during a successful
  same-person method refresh. No session, authorization or ceremony code changes.
- Map known web/local/native ways explicitly; unsupported ways say unavailable.
  Native labels are tested with synthetic responses on Linux, not a native build.

The actual failed macOS job 141486288256 of ready run 46307376473 was downloaded
and inspected. Its FourFixes clipping and NamesAndWidths 200-character failures
come from the new wrapping rule applying to technical columns. Wrapping now
applies only to the compact Overview; technical output retains existing clipping
and full tooltip. Its passkey test clicked before the new asynchronous availability
read offered the action; that test now waits for the real supported action before
using the original list/removal assertions. The Japanese narrow-row log shows a
selected row but the narrow list in Work. The synthetic test now waits for React's
actual narrow layout and verifies focus before native Enter activation. This is
not a claim to have reproduced or accepted the macOS behavior locally: the
replacement head still needs its own full hosted Linux/macOS run.

New account interaction cases consume a link proof, or start with an expired
proof, then exercise the unchanged own-person passkey check/adoption. Even a
subsequent refused registration must show the adopted method, retain the same
open dialog/page and real person-scoped channel selection, and report refusal
without claiming a save. Only the exact deliberate synthetic ceremony routes
may be written; every other mutation/authorization mismatch fails the fixture.
The pending passkey-list response also proves no action is offered before the
supported read completes. Browser credential methods are mocked; there is no
real authenticator, account, daemon or provider.

The history regression holds the older response, expands and focuses an
original inner tool detail with the keyboard, then checks the same DOM nodes,
open states, focused summary and <=2px semantic scroll anchor after prepend.
A delayed then refused B read checks a reused narrow pane never displays A's
request. Pure grouping cases cover prepend, append, split keys and immutability.
Known and unknown method mappings include both passkey flags.

Initial test-harness failures (a missing synthetic /signin fallback, comparing a
DOM child recreated by the existing terminal probe, and a selector matching the
outer group instead of its semantic inner entry) were corrected. They are not
counted as product regressions or passing acceptance. The original screenshots
above document the initial UI comparison; the repair evidence is the focused
interaction and removal controls, not a new production-screen claim.

Replacement-source local verification (serial Linux): pinned Node 24.22.1
`npm ci --ignore-scripts`; 197 web checks pass, zero failures/skips. Pinned build
and a second build are byte-identical. Combined settings/overview/account plus
prior channel/navigation synthetic regressions pass in 18.062s; focused real
in-process authority/session/member tests pass in 1.129s. Formatting is clean,
serialized vet and diff checks pass. Six disposable compiling removal controls
fail the intended behavioral assertions: original nested-detail key, original
untagged request cache, missing account observer for consumed and expired proof,
old native-method guess, and wrapping applied to technical columns. Original
sources and generated assets are unchanged by the controls. Full ready-H and
actual-M CI and fresh independent source reviews are still required; the failed
old head has not been retried or accepted.

### Linux technical-header correction

Full ready-H run 46311476115 attempt 1 on dc7e9828 finished FAILED: macOS job
141499305383 succeeded, but Linux job 141499305397 failed the unchanged
NamesAndWidths/text_columns contract. The English agent header's nowrap rule
forced a 131px column showing 17 characters, beyond the existing 12–16 bound.
This is a concrete layout regression, not a startup transient or retry request.

The synthetic fixture now uses the same invented title/model/branch/output and
all technical values at a 1600px viewport. Its actual glyph/ellipsis measurement
reproduces 17 characters in 131.484375px before the fix. Allowing only the English
agent heading to wrap at words yields 12 characters in 106.875px; title width
grows from 615.046875px to 639.65625px and still shows 60 characters. Japanese
headings retain nowrap and horizontal text. The original hosted 12–16 and
30-character minimum assertions are unchanged. Removing only this language-
scoped rule makes the synthetic glyph regression fail again; no CSS-property
assertion or changed acceptance bound substitutes for readable content.

Only this PR's isolated Overview stylesheet and synthetic fixture change in
this correction, plus generated assets and evidence. The successful dc7e9828
macOS job is not accepted for the replacement head: fresh independent source
reviews and full hosted Linux/macOS plus exact actual-main CI remain required.

After the header correction: pinned npm ci/check (197 pass, zero failures/skips),
reproducible two-build embedded assets, combined serial synthetic regressions
17.972s and real in-process authority regressions 1.083s all pass. Formatting,
serialized vet and diff checks pass. The isolated header-rule removal fails the
actual glyph assertion again; original sources/build remain unchanged. Earlier
six repair and four server-guard removal receipts remain historical evidence
for their unchanged source, not new hosted-CI acceptance.
