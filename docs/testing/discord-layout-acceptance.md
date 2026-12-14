# Discord layout capture acceptance

This is documentation-only preparation for [#2497](https://github.com/yousan/hataori/issues/2497),
part of [#613](https://github.com/yousan/hataori/issues/613). It maps the parent's
missing evidence to existing driver assertions and a future replacement procedure.
It supplies no events, tests, driver changes or client observations. **All new
layout-bundle evidence is MISSING; all acceptance executions below are NOT RUN.**
Neither this document nor its merge completes #613 or clears its dependency,
capability, maintainer, real-service, review, merge or actual-main gates.

## Recorded merged baseline

Repository paths, symbols, assertions and command targets were checked against
merged main **`7b69699ac2d9e1ff22ab93c0ccf5b91964de9b42`** on 2026-12-15.
The preparatory issues #2315 and #2331 are closed; their tools are on this
baseline. Recheck this inventory against the revision used for future acceptance.
Issue requirements describe expected behavior, not observed service behavior.

| Source | What was checked |
| --- | --- |
| [Overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver) and [section 7.2](../design/overview.md#72-dashboard) | Surface layout contract and the dashboard tree's chat order, visible channels and active threads |
| [Driver layout](../../internal/surface/discord/layout.go) | `layoutEvent`, `Layout`, `voice`, `newSession`, `flagObfuscated` |
| [Gateway dispatch](../../internal/surface/discord/driver.go) | `dispatch` forwards layout events and calls `layoutChanged`; READY calls `newSession` |
| [Driver layout tests](../../internal/surface/discord/layout_test.go) | `TestLayoutFromTheGateway`, its `check` helper, and `TestLayoutForgetsServersANewSessionDoesNotList` |
| [Capture checks](../../internal/surface/discord/captures_test.go) | `TestCapturesAreScrubbed` scans `testdata/v10/*/*.json`; `TestLeakShapes` checks detector controls |
| [Capture README](../../internal/surface/discord/testdata/README.md) | Existing provenance, envelope formats and order-preserving ID scrubbing |
| [Collection procedure](../../internal/surface/discord/testdata/layout-capture.md) and [scrubbing procedure](../../internal/surface/discord/testdata/layout-scrub.md) | Authorized setup, checklist, missing observations, validation and privacy review |
| [Offline tool wrappers](../../internal/surface/discord/layout_capture_tool_test.go) | `TestLayoutCaptureToolOffline` and `TestLayoutScrubToolOffline` invoke the existing Python tests |
| [Front-end layout](../../internal/chat/layout.go) and [tests](../../internal/chat/layout_test.go) | `LayoutChanged`, `recordLayout`, `TestLayoutTriedAgain` |
| [Core layout](../../internal/core/layout.go) and [tests](../../internal/core/layout_test.go) | `SetLayout` replaces the recorded client layout; `TestLayoutWhoSeesWhat`, `TestLayoutWithoutItsEventIsNotKept` |

All capture references below are relative to
[`internal/surface/discord/testdata/v10/`](../../internal/surface/discord/testdata/v10/).
Existing supporting files checked at this baseline are
[`third/rest-get-channel.json`](../../internal/surface/discord/testdata/v10/third/rest-get-channel.json),
[`bot/gw-05-THREAD_CREATE.json`](../../internal/surface/discord/testdata/v10/bot/gw-05-THREAD_CREATE.json),
[`second/rest-thread-without-message.json`](../../internal/surface/discord/testdata/v10/second/rest-thread-without-message.json),
[`bot/gw-17-THREAD_UPDATE.json`](../../internal/surface/discord/testdata/v10/bot/gw-17-THREAD_UPDATE.json),
[`second/rest-set-thread-archived.json`](../../internal/surface/discord/testdata/v10/second/rest-set-thread-archived.json)
and [`bot/gw-01-READY.json`](../../internal/surface/discord/testdata/v10/bot/gw-01-READY.json).
REST objects reused as event data are real objects, not observations of those
Gateway transitions. The older trimmed
[`calls/gw-guild.json`](../../internal/surface/discord/testdata/v10/calls/gw-guild.json)
retains roles and is refused by the layout-bundle scrubber. It is **not** a
substitute for the new bundle. The future `v10/layout/` directory does not exist
at this baseline; references to it below are destinations, not evidence.

## Event-to-assertion mapping

`check(label, told, ...)` compares the complete `Layout().Groups` and cumulative
`s.layouts` notification count. Counts below identify current assertions; they
are not prescribed counts for a future capture sequence. Each report step is
named exactly as in the linked collection procedure. All eleven report steps
remain **MISSING**, with acceptance execution **NOT RUN**.

| Event or transition / report step | Existing input and assertion in `TestLayoutFromTheGateway` | Required genuine capture and expected layout change |
| --- | --- | --- |
| Initial `GUILD_CREATE` / `guild-create` | Composed guild around captured channel and thread objects; `after Guild Create` (1) | MISSING: trimmed available guild with its channels/categories/active threads. Replace that server's layout; uncategorized channels first, then populated categories by position/ID; active threads newest first. Preserve names, URLs and notification assertion. |
| Obfuscated channel in `GUILD_CREATE` / `guild-obfuscated` | Composed `hidden`, `hiddenCategory`, `hiddenChild`, with `1 << 17`; same initial assertion excludes hidden children and the empty category | MISSING: genuine obfuscated channel in the initial guild. Exclude it and categories with no visible child. An obfuscated category with a visible child has a blank name in `Layout`, but that variant has no dedicated current assertion. Do not claim it covered. |
| `CHANNEL_CREATE` / `channel-create` | **No standalone event/input/assertion**; visible channels currently enter through composed `GUILD_CREATE` | MISSING: creation of a disposable visible channel. Future replacement coverage must assert its addition to the correct group, ordered by the comparator, and a change notification. This is a coverage gap, not an existing passing regression. |
| `CHANNEL_UPDATE` rename / `channel-rename` | Composed `moved` changes name, parent and position together; `after a channel moved` (7) expects `#rules-v2` | MISSING: before/after unobfuscated objects differing in name. Assert the new name and unchanged identity/placement for a rename alone. A permission mask/reveal is not a rename. |
| `CHANNEL_UPDATE` category move / `channel-move` | Same `moved` input; same assertion moves rules from Info to Work and removes now-empty Info | MISSING: known before/after category parents. Assert removal from the old category, addition to the new one and omission of an emptied group. |
| `CHANNEL_UPDATE` position / `channel-position` | Same `moved` input with position 0; same assertion puts rules before builds | MISSING: known before/after position. Assert the changed order within its type class; no standalone position-only assertion exists today. |
| Permission loss `CHANNEL_UPDATE` / `channel-obfuscated` | Composed `hiddenBuilds`, followed by channel deletion; `after a channel hidden and one deleted` (9) | MISSING: a previously visible channel becomes obfuscated after loss of VIEW_CHANNEL. Assert its disappearance at that transition, retaining visible siblings. Current combined check does not isolate this notification from deletion. |
| `CHANNEL_DELETE` / `channel-delete` | Captured REST `channel` object dispatched as a delete; same combined assertion (9) drops the uncategorized lobby | MISSING: actual delete event for the observed disposable channel. Assert channel removal, hidden empty groups and absence of its threads; `layoutEvent` removes child threads too, though the current test does not independently inspect that internal cleanup. |
| `THREAD_DELETE` / `thread-delete` | Composed identifiers/type; `after a delete` (5) removes second thread, preserves renamed first | MISSING: actual deletion of an active disposable thread. Assert only that thread disappears and one notification is added. |
| Permission-grant `THREAD_LIST_SYNC` / `thread-list-sync` | Composed guild/channel IDs and captured second thread; `after a thread list sync` (6) replaces lobby threads while preserving deploys' `other` thread | MISSING: sync containing active threads after access is granted, with private operator notes connecting the grant and event. Assert replacement for the listed channels and preservation of unrelated threads. Mere receipt, or an empty sync, does not prove this scenario. |
| Unavailable `GUILD_DELETE` / `guild-unavailable` | Composed `id` and `unavailable: true`; `after the server became unavailable` (10) expects no groups | MISSING: genuine service-unavailability event. Assert server layout removal. Bot removal is different evidence; do not cause an outage or change a flag to fill this row. |

Preserve these adjacent transitions and restart guards when replacing the
composed inputs; existing captures do not fill the eleven missing bundle rows:

| Transition | Current support and assertion | Future verification boundary |
| --- | --- | --- |
| Active threads at startup | Captured first/second objects plus composed `other`; initial `lobby` puts second before first, deploys retains other | Real initial guild must establish these relationships. `THREAD_CREATE` is handled by the driver but no standalone create is dispatched in this test; the layout collector does not collect that kind. |
| Thread rename | `deliver` of `bot/gw-17-THREAD_UPDATE.json`; `after a rename` (2) | Keep captured rename regression and newest-first ordering. |
| Archive | REST `second/rest-set-thread-archived.json` dispatched as `THREAD_UPDATE`; `after an archive` (3) | Keep exclusion of archived threads. REST response is not a captured Gateway archive event. |
| Unarchive | REST second object dispatched as `THREAD_UPDATE`; `after an unarchive` (4) | Keep restoration and newest-first order; no genuine unarchive event is supplied by this preparation. |
| New Gateway session | `TestLayoutForgetsServersANewSessionDoesNotList`: two composed guilds and captured READY; `newSession` drops the unlisted guild and keeps the listed one | Keep this regression. Subsequent `GUILD_CREATE` must replace retained guild channels/threads rather than merge stale entries. That second-create replacement has no dedicated current assertion; future acceptance must verify it, not infer it from the READY test. |

## Bounded replacement and regression procedure

1. Use only an **explicitly authorized isolated Discord test bot/application and
   server**, with disposable consented fixture content, for future collection
   **and client observations**. This document grants no such authorization.
   Follow the linked collection and scrubbing procedures, including their intent,
   privacy and incomplete-run checks; do not copy their setup into this document.
   Stop at missing authorization/capability. Record genuine unavailable-guild
   evidence only if it occurs. No production access or client observation is
   needed to review this preparation.
2. Reconcile each report step and private operation note with an actual envelope
   and before/after objects. Keep raw/report material private and separate from
   service fixtures. Review scrubbed JSON manually and record API version, date,
   trimming, per-file operation and all remaining gaps in the capture README.
   Only reviewed events belong in the future `v10/layout/` destination. Do not
   invent payloads, relabel events, use a report as a capture or silently edit
   scrubbed ordering fields. ID scrubbing must preserve comparisons.
   Each run restarts event filenames, and independently scrubbed bundles assign
   IDs independently. Keep runs as separate replay cases with collision-free
   flat fixture filenames under `v10/layout/`; record the original-to-committed
   filename correspondence in the README. Do not overwrite files or splice
   independently scrubbed runs (or old captures) into one state sequence.
   Assertions spanning runs need reviewed evidence of a common identity mapping
   that preserves same-entity relationships and ordering. Without it, leave
   cross-run continuity MISSING, including any restart case that depends on it.
3. In the parent's future fixture-replacement change, use actual envelope data
   through the existing test helpers. Replace composed inputs row by row;
   preserve full groups, names/URLs, unrelated threads, notification counts and
   the final zero-REST assertion. Split the bundled channel updates as supported
   by real captures. Close the explicitly identified coverage gaps only with
   real input; do not make this document a source of new payloads or tests.
   Adjust expected identities/counts to the observed sequence without weakening
   the behavioral assertions. Where the service differs from documentation,
   record the difference and make the driver follow the capture under #613.
4. Preserve gateway-only behavior, hidden-channel filtering and startup layout
   replacement. Inspect `newSession`, the new `guildLayout` allocated for each
   `GUILD_CREATE`, front-end connect recording and core `SetLayout` replacement.
   The READY test alone proves neither a second-create replacement nor a daemon
   restart. Verify these two cases separately with authorized, identity-consistent
   before/after evidence; never mutate captures to create stale entries.

   **A new Gateway session in the same Driver:** start with a known channel/thread
   that is absent from the later real guild snapshot. Pass only if `newSession`
   drops guilds omitted by READY, retains listed guilds until their GUILD_CREATE,
   and that create replaces old channels/threads rather than merging them.
   Compare driver output before READY, after READY and after GUILD_CREATE; after
   recording settles, core must reflect the current snapshot too. The collector
   neither saves READY nor reconnects. Without suitable real READY and
   same-instance state evidence, this case remains MISSING / NOT RUN.

   **A daemon restart:** driver guilds and core layouts are in memory and start
   empty. Record the pre-restart layout and the authorized test server's current
   guild evidence after restart. Pass only if the connect-to-`SetLayout` path
   republishes that current layout in core, current channels/threads appear in
   driver and core, and stale pre-restart entries do not reappear. Do not require
   retaining a pre-restart snapshot across this restart. These are future
   isolated acceptance cases, not commands to restart a running deployment.
   Record those unexecuted acceptance cases as NOT RUN until exercised
   with authorized evidence; do not claim existing tests cover them fully.
5. Run the applicable focused commands below on the future head. In an isolated
   development checkout, apply each relevant negative control separately, run
   the matching assertion and record the expected failure; restore the guard
   and require a pass. A mutation that still passes exposes a missing regression.
   Never weaken an assertion to manufacture success, commit negative controls,
   or mutate service evidence. Full CI, required reviews, merge-result and
   actual-main gates remain governed by [the merge gate](../testing.md#the-merge-gate).

| Negative control: temporarily remove/revert this guard | Assertion that must detect it / known limit | Result |
| --- | --- | --- |
| In `layoutEvent`, omit the channel upsert for `CHANNEL_UPDATE` | `after a channel moved` and the hidden/deleted check must reject stale name/parent/position/visibility | NOT RUN |
| Remove `c.Flags&flagObfuscated == 0` filtering in `Layout` | `after Guild Create` rejects hidden children and the hidden-only group; combined hidden/deleted check rejects visible builds | NOT RUN |
| Remove `group`'s `len(cs) == 0` early return | Initial layout rejects the empty hidden category; moved assertion rejects empty Info | NOT RUN |
| Omit `delete(g.channels, c.ID)` for `CHANNEL_DELETE` | Combined hidden/deleted check rejects the surviving lobby | NOT RUN |
| Omit `delete(g.threads, c.ID)` for `THREAD_DELETE` | `after a delete` rejects second thread remaining | NOT RUN |
| Remove `putThread`'s archived-thread deletion | `after an archive` rejects an archived thread remaining | NOT RUN |
| Skip `THREAD_LIST_SYNC` removal of existing threads in affected channels | `after a thread list sync` rejects renamed first thread remaining | NOT RUN |
| Remove the `channel_ids` scope restriction so sync deletes all guild threads | Same sync assertion rejects disappearance of deploys' unrelated `other` | NOT RUN |
| Omit guild deletion for `GUILD_DELETE` | `after the server became unavailable` rejects stale groups | NOT RUN |
| Remove `newSession`'s deletion of guilds omitted by READY | `TestLayoutForgetsServersANewSessionDoesNotList` rejects the unlisted guild | NOT RUN |
| Replace `gl := newGuildLayout()` in `GUILD_CREATE` with reuse of the old guild | Future second-create replacement assertion must reject stale channels/threads; **no dedicated existing regression**, so current tests cannot be cited as proof | NOT RUN |
| Remove `defer layoutChanged(sink)` in `dispatch` | `check`'s `s.layouts != told` detects missing notifications | NOT RUN |
| Remove the `voice(x.Type)` comparator term; then separately reverse position comparison, then ID comparison in `Layout` | Initial/moved assertions detect voice-before-text and position regressions. Stage and equal-position ID controls require the ordering cases below; no dedicated existing tie/stage assertion | NOT RUN |
| Introduce a REST lookup into layout maintenance/reading | Final `len(r.calls) != 0` guard must reject it; assert no REST calls even when captures change | NOT RUN |

The last row names the existing regression guard, not permission to add a live
request. For creation, second-create replacement and ordering gaps, no successful
negative-control result can be claimed before suitable real evidence and focused
coverage exist. Full-guild sync (omitted `channel_ids`) and listed channels with
no threads are implemented in `layoutEvent` but not separately asserted by the
current sync input; retain those semantics without claiming them observed.

## Separate client-order comparison

The comparator expresses **expected** order. It does not establish what a
Discord client displayed. Compare the same authorized test server, permissions,
category and observation time with matching captured channel objects. Record
client name/platform/build or version and date/time for **each** row, ordered
scrubbed channel IDs/names from the client, the driver output, capture file and
sequence references, and any discrepancy. Keep raw IDs and private screenshots
out of public evidence; publish only reviewed scrubbed references. Never infer
client order from JSON array order or the collector checklist. Record the actual
comparison, client/version/date, matching capture references and discrepancies
in the capture README as #613 requires, or link its reviewed publishable evidence
there; the ledger alone does not satisfy that README requirement.

| Case | Expected from `Layout` / current assertion | Observed client order | Client / version / date | Matching capture references | Result |
| --- | --- | --- | --- | --- | --- |
| Text-family versus voice/stage, even with a lower voice/stage position | Text/announcement/forum/media before voice/stage. Initial test covers text versus voice only | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Text-family channels, different positions | Ascending `position`; current builds/deploys and moved rules expectations | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Voice and stage channels, different positions | One shared class, ascending `position`; no stage assertion today | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Text-family channels tied on position | Ascending numeric snowflake ID; no dedicated tie assertion | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Voice/stage channels tied on position | Ascending numeric snowflake ID across that class; no dedicated tie assertion | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Text versus voice/stage tied on position | Type class wins before ID, even when the voice/stage ID is lower; no dedicated tie assertion | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Uncategorized channels and categories | Uncategorized group first, populated categories by position then numeric ID; initial test covers position, not category ID ties | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |
| Active threads under a channel | Descending numeric ID (newest first); current first/second assertions | MISSING | MISSING / MISSING / MISSING | MISSING | NOT RUN |

An ID tie-break means **distinct channel IDs with equal positions**; identical
IDs denote the same channel. If the authorized fixture cannot expose a tie,
leave that observation MISSING. An expected/observed mismatch is a parent finding,
not a reason to write the expected value into the observation column.

## Command audit and blank acceptance ledger

These existing command targets were source-checked at the recorded baseline:
test names exist, Go commands run from the repository root, and the Python
commands in the linked procedures run from the Discord testdata directory.
The collector and scrubber entry points
[`capture_layout.py`](../../internal/surface/discord/testdata/capture_layout.py) and
[`scrub_layout.py`](../../internal/surface/discord/testdata/scrub_layout.py), plus
[`test_capture_layout.py`](../../internal/surface/discord/testdata/test_capture_layout.py) and
[`test_scrub_layout.py`](../../internal/surface/discord/testdata/test_scrub_layout.py),
exist there. Command inspection is not command execution or acceptance evidence.

```sh
GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestCapturesAreScrubbed$' -count=1
GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestLayout(CaptureToolOffline|ScrubToolOffline|FromTheGateway|ForgetsServersANewSessionDoesNotList)$' -count=1
GOMAXPROCS=4 go test ./internal/chat -run '^TestLayoutTriedAgain$' -count=1
GOMAXPROCS=4 go test ./internal/core -run '^TestLayout(WhoSeesWhat|WithoutItsEventIsNotKept)$' -count=1
```

Do not enable live-service tests to execute these offline commands. tmux checks
stay CI-only. This preparation executes no acceptance tests; local document
validation and CI evidence belong on its PR, separate from this blank parent
ledger. At future acceptance, fill one copy of the following for every event,
ordering case, regression command and negative control; retain missing rows.

| Field | Value |
| --- | --- |
| Acceptance case / report step | — |
| Parent issue / future implementation PR | — |
| Implementation head / merged-main revision | — |
| Authorization reference for isolated bot/server and client observation (no credentials) | — |
| Collection date / API version / setup / trimming | — |
| Raw evidence custody reference (private) | — |
| Reviewed scrubbed capture paths / event sequences / before-after references | MISSING |
| Client name / platform / version / observation time / scrubbed observation reference | MISSING |
| Expected layout / ordering | — |
| Observed layout / ordering / discrepancy | MISSING |
| Positive command / output reference / result | NOT RUN |
| Negative control guard / failing assertion / output reference | NOT RUN |
| Restored guard / passing output reference | NOT RUN |
| Reviewer / head-bound review evidence | — |
| CI Linux / macOS / merge-result / actual-main evidence | NOT RUN |
| Remaining gaps / owner decisions | — |

A complete report must retain #613's original criteria and owner decisions,
including real client observations and missing raw events. Tool preparation,
a source audit, a green synthetic test or this document's approval cannot be
reported as parent completion.
