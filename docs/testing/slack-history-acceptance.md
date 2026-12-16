# Slack history cursor and inaccessible-conversation acceptance

Documentation-only preparation for [#2503](https://github.com/yousan/hataori/issues/2503),
the history slice of [#1362](https://github.com/yousan/hataori/issues/1362).
**All acceptance runs and negative controls below are NOT RUN.** This adds no
driver, fixture or test and makes no claim that Slack catch-up or #1362 is
complete. MISSING means evidence is absent; NOT IMPLEMENTED means the execution
path is absent. Neither is a passing result.

## Recorded source revision

Repository paths, symbols, selectors and capture facts were checked against
merged main **`791ac1b0c44b5f1e97f232594e1b28af5b4dacf9`** on 2026-12-16
(first checked at `0be776cb782cccdd630c7e85f197beef98fc35ec` on 2026-12-15).
Recheck them at the eventual tested revision. The open parent supplies
requirements, not implementation evidence.

| Boundary | Merged source / existing check |
| --- | --- |
| `Driver.Since`: messages after the cursor; gone errors wrap `ErrGone` | [surface.go](../../internal/surface/surface.go); [overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver) and [section 8, Slack](../design/overview.md#8-phases) |
| Exact timestamp selection, order, overlap and invalid/conflicting input | [history_page.go](../../internal/surface/slack/history_page.go), [history_page_test.go](../../internal/surface/slack/history_page_test.go): `TestReduceHistoryPages`, `TestReduceHistoryPrecision`, `TestReduceHistoryRefusesInvalidInput` (#1354) |
| Bounded normalized page acquisition; partial reads discarded | [history_reader.go](../../internal/surface/slack/history_reader.go), [history_reader_test.go](../../internal/surface/slack/history_reader_test.go): `TestReadHistoryOverlappingPages`, `TestReadHistoryBoundsAndContinuation`, `TestReadHistoryRejectsWrongConversationAndConflicts`, `TestReadHistoryConversationGuard`, `TestReadHistorySnapshotsReaderBuffers`, `TestReadHistoryCancellationAndReaderError`, `TestReadHistoryCancellationBeforeCompletion`, `TestReadHistoryValidationAndEmptyCompletion` (#1585) |
| Shared admission and bounded safe read retries | [pacer.go](../../internal/surface/slack/pacer.go), [paced_call.go](../../internal/surface/slack/paced_call.go); `TestPacerMethodRetry`, `TestPacerCancellation`, `TestPacedCallReadsCanRetryAndAttemptsAreBounded`, `TestPacedCallEveryAttemptObtainsFreshAdmission` in their respective `_test.go` files |
| Caller cursor and gone/error distinction | [catchup.go](../../internal/chat/catchup.go); [gone_test.go](../../internal/chat/gone_test.go) `TestGoneConversationIsAskedForOnce`; [catchup_test.go](../../internal/chat/catchup_test.go) `TestCursorStaysWhenAFailureComesBetween` |
| Captured-body wire pieces, unit-tested only and not called from `readHistory` or any driver | [history_request_wire.go](../../internal/surface/slack/history_request_wire.go) `TestEncodeHistoryRequestWireMatchesCapturedSequences`; [history_page_wire.go](../../internal/surface/slack/history_page_wire.go) `TestDecodeHistoryPageWireFollowsCapturedChains`, `TestDecodeHistoryPageWireAdversarialMutations`; [history_error_wire.go](../../internal/surface/slack/history_error_wire.go) `TestClassifyHistoryWireRecordedGone`, `TestClassifyHistoryWireAdversarial`; [history_projection.go](../../internal/surface/slack/history_projection.go) `TestProjectHistoryPageReplaysCapturedChains` |
| Capture provenance, constraints and remaining #341 gates | [testdata/README.md](../../internal/surface/slack/testdata/README.md) |

The history tests supply normalized domain values, not recorded Slack output.
The chat tests use a fake surface. Neither proves the captured-response
integration. The wire pieces in the table above encode requests, decode page
framing, classify recorded responses and project one captured body each, but no
production code calls them. **NOT IMPLEMENTED at this revision:** a request
driver that sends those requests and connects them to `readHistory`, pacing
around those wire reads, a registered Slack `Driver.Since`, and a local
captured Web API replay server for this path.
[cmd/hataori/main.go](../../cmd/hataori/main.go) registers Discord, not Slack.
The helper propagates a supplied `ErrGone`; it does not classify Slack errors.

## Available capture pages

All paths in this inventory are relative to
`internal/surface/slack/testdata/captures/`. `bot` abbreviates
`bot-2026-11-28/`; `formats` abbreviates `formats-2026-11-28/`;
`person` abbreviates `person-2026-11-28/`. They are separate runs with separate
scrubbed identity/timestamp mappings. Never join their conversations or cursors.
These are private-channel HTTP recordings, not public-channel or SDK evidence.

| ID | Exact files | Observed pagination and coverage |
| --- | --- | --- |
| H-BC | `bot/00032-history-1.json`, `bot/00033-history-2.json` | `conversations.history`, `oldest=1000000000.000049`, `limit=2`; next cursor `opaque-23` then terminal `has_more=false`; three unique channel messages |
| H-FC | `formats/00035-format-history-1.json`, `formats/00036-format-history-2.json`, `formats/00037-format-history-3.json` | `conversations.history`, `oldest=1000000000.011803`, `limit=2`; `opaque-21`, then `opaque-23`, then terminal; five unique channel messages |
| H-BT | `bot/00030-replies-1.json`, `bot/00031-replies-2.json` | `conversations.replies`, root `1000000002.464549`, same oldest as H-BC; `opaque-20` then terminal; root repeated, only two of the reported three replies returned |
| H-FT | `formats/00033-format-replies-1.json`, `formats/00034-format-replies-2.json` | `conversations.replies`, root `1000000002.485449`, same oldest as H-FC; `opaque-17` then terminal; root repeated, only three of the reported four replies returned |
| H-GT | `bot/00034-missing-thread.json` | `conversations.replies` for a nonexistent root: HTTP 200, `ok=false`, `error=thread_not_found` |
| H-GC | `bot/00035-no-bot-history.json` | `conversations.history` for the designated channel with no bot: HTTP 200, `ok=false`, `error=channel_not_found`; inaccessible is not evidence of deletion |
| H-DM | No direct-history page | **MISSING**. `bot/00003-open-dm.json` is an open response; `person/00028-envelope.json` is a direct inbound event. Neither is a `conversations.history` DM response |
| H-GD | No gone/inaccessible direct-history response | **MISSING** |
| H-PUB | No public-channel history | **MISSING** |
| H-429 | No 429 / Retry-After response | **MISSING**; `bot/00151-rate-result.json` records `hit_rate_limit=false` |

In H-BT the reply posted by `bot/00021-post-thread-2.json` is absent. In H-FT
the metadata reply posted by `formats/00027-format-thread-metadata.json` is
absent. Do not add them to a response or infer completeness from a terminal
cursor. Even the first replies pages return three entries despite `limit=2`:
the message budget counts the root and every returned entry, not the requested
wire limit. The normalized reader's `Limit` is a remaining total budget and
must not be exceeded by its callback.

## After, order and overlap oracle

`After` is the original `historyReadRequest.After` / `Since` cursor. It stays
unchanged for the entire page chain. The wire pagination `cursor` is instead
an opaque continuation. It never becomes `After` or a durable message cursor.
An empty After selects all available normalized messages. Otherwise require
unsigned decimal timestamps with digits on both sides of the dot, compare
exactly, and select **strictly greater** timestamps. No float or nanosecond
rounding: `10.000000000000000002` is after `10.000000000000000001`.
Leading integer zeroes and trailing fractional zeroes do not change equality.

For each capture chain, normalize only its recorded messages for its requested
conversation, then use these exact ascending cursor lists as the oracle:

| Chain | Unique cursors, oldest first |
| --- | --- |
| H-BC | `1000000002.464549`, `1000000003.840689`, `1000000005.238849` |
| H-FC | `1000000002.485449`, `1000000003.863669`, `1000000005.248549`, `1000000006.627819`, `1000000008.000409` |
| H-BT | `1000000002.464549`, `1000000006.615329`, `1000000008.012749` (recorded subset only) |
| H-FT | `1000000002.485449`, `1000000009.370349`, `1000000010.764869`, `1000000013.552179` (recorded subset only) |

For normalized selection, check empty After, the captured oldest, each listed
cursor and a cursor after the last. At each listed cursor, require exactly the
suffix after it, once each; at/after the last, require empty output. For example,
H-BC at `1000000003.840689` yields only `1000000005.238849`.
Also check equivalent decimal spelling and high precision using the existing
normalized tests; these are policy checks, not new wire captures.

The channel pages arrive neither globally oldest-first nor newest-first. Sort
the whole acquired chain, not each page alone. Repeated thread roots must
normalize to the same `surface.Inbound` before deduplication: raw root copies
have different transport `block_id` values. A wire decoder must not leak those
irrelevant differences into normalized identity. A timestamp with conflicting
normalized fields refuses the whole reduction, including conflicts before After.
An invalid cursor, empty message reference, or foreign channel/thread also
refuses the whole result; never silently filter those entries as old messages.
Channel-history roots belong to the requested channel conversation; replies
belong to the requested channel/root conversation. Do not derive that boundary
solely from presence of a message's `thread_ts`.

H-BT/H-FT can verify subset order and overlap in a decoder/reducer check, but
**cannot pass a complete-history acceptance run**. The wire reader must report
the known incomplete/uncertain read as an error rather than supply `Next=""`
as authoritative exhaustion. `readHistory` trusts that callback assertion and
does not inspect reply counts. No completed cursor may be inferred from this
subset. Direct-history acceptance stays NOT RUN (H-DM MISSING).

## Bounded read and continuation checks

Each row requires an error, `Complete=false`, no returned messages and no
durable cursor change on failure. The sole success alternative is an
authoritatively exhausted chain with `Complete=true`, possibly empty.

| ID | Procedure and required observation | Existing normalized check / evidence gap |
| --- | --- | --- |
| B1 | Supply positive page/message bounds; use at least 2/4 for H-BC and 3/5 for H-FC. Record every `Conv`, After, continuation and remaining Limit. First continuation is empty; each later one exactly matches the prior Next. Conv and After never change | `TestReadHistoryOverlappingPages`; capture wire integration NOT IMPLEMENTED |
| B2 | End the page budget while Next is nonempty, or exhaust the message budget with continuation remaining. Count overlaps and pre-After entries against that budget. No extra call and no partial success | `TestReadHistoryBoundsAndContinuation` |
| B3 | Callback exceeds remaining Limit, including a terminal page: fail. Exhausting the budget exactly on an authoritative terminal page may succeed | `TestReadHistoryBoundsAndContinuation`; terminal boundary follows `readHistory` |
| B4 | At the normalized seam, return a repeated continuation (including a cycle) or messages for another conversation: refuse without looping or accepting foreign data. At the future wire/request-binding seam, attempt token reuse under a different Conv/After and require rejection | `TestReadHistoryBoundsAndContinuation`, `TestReadHistoryConversationGuard`; token-to-request scope is the wire reader's responsibility, not encoded in `historyReadPage` |
| B5 | A valid wire terminal is `has_more=false` with no next token: H-BC/H-FC omit `response_metadata` entirely at the terminal, which is valid pagination exhaustion. A nonterminal `has_more=true` needs a usable next token. Unknown/contradictory exhaustion signals, a terminal with a nonempty token, or response/request chain mismatch must fail closed; do not guess a timestamp from a token. Valid pagination exhaustion alone does not resolve H-BT/H-FT's known missing messages | Page framing only, unit level: `TestDecodeHistoryPageWireFollowsCapturedChains`, `TestDecodeHistoryPageWireAdversarialMutations`; request/response chain binding and connection to `readHistory` NOT IMPLEMENTED; malformed-wire capture MISSING |
| B6 | Cancel before first call (zero calls), during a read, between pages, or immediately before completion. Require cancellation, no messages, no retry by `readHistory` and no cursor change | `TestReadHistoryCancellationAndReaderError`, `TestReadHistoryCancellationBeforeCompletion` |
| B7 | After a successful first page, inject a reader error or transport interruption on the next call. Preserve the error; discard the first page. Retry a fresh bounded read from the unchanged durable After, never from a partial maximum timestamp | reader-error propagation exists; later-page failure and durable integration are future assertions |
| B8 | Invalid Conv, After, nonpositive bounds or nil reader refuses before any callback; a genuinely empty terminal normalized page succeeds with Complete true | `TestReadHistoryValidationAndEmptyCompletion`; captured empty successful wire history MISSING |
| B9 | Let the reader reuse message/slice/pointer buffers. Earlier pages remain snapshots; conflicting copies still fail | `TestReadHistorySnapshotsReaderBuffers` |

Continuation cycles and messages for a wrong conversation may be injected at
the normalized callback seam with a request-recording script. These are not
captured Slack errors. An opaque token's foreign origin cannot be inferred
from `historyReadPage`; verifying Conv/After binding belongs to the future
candidate's wire/request-binding seam, with a script that tracks token origin
and asserts rejection. Do not alter a JSON capture to manufacture malformed
wire evidence. Cancellation and a withheld response are local fault injection;
record the exact injection separately from the unchanged captured payload.

## Gone versus unknown/transient errors and pacing

Future capture-backed verification (all NOT RUN; replay path NOT IMPLEMENTED):

1. Use a test-owned loopback server and the candidate's actual wire decoder,
   driver and normalized reducer. Script only the recorded method, channel,
   root, oldest, limit and continuation sequence from one run; fail on any
   unexpected request or unconsumed response. Record any nonsecret substitution.
   Never contact Slack, load account configuration, or start a capture here.
2. Replay H-GT and H-GC independently. Both are HTTP 200 API failures, never
   successful empty history. Require `errors.Is(err, surface.ErrGone)` through
   `Driver.Since`, no returned partial history and no cursor advancement. For
   H-GC this verifies the parent's inaccessible-conversation criterion, not a
   claim that the channel was deleted. H-GD remains MISSING. The unit check
   `TestClassifyHistoryWireRecordedGone` maps these two bodies to ErrGone; it
   does not go through `Driver.Since` and is not this replay.
3. Exercise the existing fake-chat gone behavior: that conversation stops being
   caught up again (`TestGoneConversationIsAskedForOnce`). In the future combined
   replay, compare the cursor before/after and verify that only the gone case
   takes that branch. `catchup.go` treats ErrGone as terminal and clears pending
   call retries; a wrong classification could permanently lose catch-up.
4. Inject cancellation, a transport interruption and an unknown normalized
   reader error, including after an earlier page. Each must remain an error
   without ErrGone, no accepted messages, no cursor advance and no terminal
   gone mark. A later complete attempt starts from the old cursor. Missing
   unknown/transient API-error captures stay MISSING; do not invent JSON to
   claim their wire classification was verified.
5. Retain the existing shared workspace pacer. History and replies use their
   own method keys (`conversations.history`, `conversations.replies`) and an
   empty channel pacing key for these reads. Each attempt and safe retry obtains
   fresh admission through `callPaced`; record max attempts and method cooldowns.
   `readHistory` itself does not retry or pace. Use the normalized pacing tests
   for bounded retry/cancellation checks. H-429 is MISSING, so wire Retry-After
   handling remains NOT RUN; recorded collector delays are not driver evidence.

For a successful channel chain, compare the complete result to the oracle and
persist only after the caller handles it successfully. For a failed page chain,
the candidate must return the error rather than `(nil, nil)`: the chat front
end otherwise treats the conversation as caught up. H-BT/H-FT must exercise
this failure boundary even though the wire chain ends. The reader owns no
durable state; verify persistence separately at the caller seam with test-owned
state. Do not write production state or claim the fake chat tests prove Slack.

After variants above are normalized reducer checks over unchanged recorded
messages. They do not establish that Slack honors a changed `oldest`/`inclusive`
query: the recorded requests use only the listed oldest values. Wire boundary
queries at message timestamps need matching captures and remain MISSING.
There is no existing command for this future combined replay.

## Negative controls

In a disposable candidate, remove only the named behavior, run the same
assertion, restore it and rerun. Record both revisions and the observed failing
assertion. Compilation errors, missing integration/captures or unrelated
failures do not prove a control. Every control is currently NOT RUN.

| ID | Remove/change | Required failure |
| --- | --- | --- |
| NC-A | Change strict After to inclusive or round timestamp precision | Equality/suffix or high-precision normalized assertion fails |
| NC-O | Remove whole-chain sorting | H-BC/H-FC output differs from the exact oracle |
| NC-D | Remove overlap deduplication | H-BT/H-FT subset reduction emits the root twice |
| NC-C | Use continuation as After, or let Conv/After change during pagination | B1 request trace or exact output assertion fails |
| NC-B | Ignore page/message bounds or repeated tokens | B2/B4 request-count bound fails; use a finite scripted reader so the control cannot hang |
| NC-P | Publish partial messages or advance cursor on a later-page failure | B7 cursor/message assertion fails |
| NC-T | Treat terminal thread pages as complete despite the captured missing replies | H-BT/H-FT incorrectly succeeds or advances cursor |
| NC-G | Drop ErrGone wrapping for H-GT/H-GC | Gone error/terminal-branch assertions fail |
| NC-E | Convert unknown/transient errors to ErrGone or successful empty history | Error identity, cursor or retryability assertion fails |
| NC-R | Skip shared method admission for a read retry | Pacing request/admission trace fails (normalized proof only until H-429 exists) |

## Blank revision-bound evidence record

Fill one record per attempt. All outcomes are NOT RUN until executed. Include
FAIL results; keep MISSING and NOT IMPLEMENTED reasons visible.

- Candidate commit / base / inspected revision: — / — / `791ac1b0c44b5f1e97f232594e1b28af5b4dacf9`
- Go / OS / driver library and version: —
- Capture paths, hashes and substitution/fault manifest: —
- Command or harness entry, bounds, deadline and request trace artifact: —
- Before/after cursor, Complete, messages, error identity and call count: —

| Evidence | Status | Observed result / artifact | Control revision and failure | Restored run |
| --- | --- | --- | --- | --- |
| H-BC/H-FC full ordered history and After suffixes | NOT RUN | — | NC-A/NC-O/NC-C NOT RUN | NOT RUN |
| H-BT/H-FT subset overlap and incomplete-chain refusal | NOT RUN | — | NC-D/NC-T NOT RUN | NOT RUN |
| H-DM/H-GD/H-PUB | NOT RUN (MISSING) | — | — | — |
| B1–B5/B8/B9 bounds, continuation, validation, snapshots (one row per case) | NOT RUN | — | NC-B NOT RUN | NOT RUN |
| B6/B7 cancellation and partial failure (one row per injection) | NOT RUN | — | NC-P NOT RUN | NOT RUN |
| H-GT/H-GC captured gone/inaccessible | NOT RUN | — | NC-G NOT RUN | NOT RUN |
| Unknown/transient error distinction | NOT RUN (API captures MISSING) | — | NC-E NOT RUN | NOT RUN |
| Pacing, retry admission and H-429 | NOT RUN (H-429 MISSING) | — | NC-R NOT RUN | NOT RUN |

## Existing commands and document review

These selectors were checked in merged source, not run as acceptance. They run
only existing normalized helper checks and require no live service:

```sh
GOMAXPROCS=4 go test -count=1 -run '^(TestReduceHistory.*|TestReadHistory.*)$' ./internal/surface/slack
GOMAXPROCS=4 go test -count=1 -run '^(TestPacer.*|TestPacedCall.*)$' ./internal/surface/slack
```

Document review checks every linked repository path, every inventory file,
the exact timestamp/continuation/count oracle and each selector against the
recorded merged-main revision. Confirm that no helper or fake test is presented
as captured integration proof. `git diff --check`, `gofmt -l .` and
`go vet ./...` validate this docs-only change; no Go package changes here.
The [merge gate](../testing.md#the-merge-gate) distinguishes docs-only CI skips
from executed Linux/macOS suites.

Thread creation/reuse, `SetThread` and direct-open mutation belong to the sibling
[#2504](https://github.com/yousan/hataori/issues/2504). This document changes no
parent criterion or owner decision. #341/#342 capture/connection acceptance,
#1362 wire integration, real-service observations, capability/maintainer gates,
independent Codex and actual Claude reviews, merge-result and actual-main gates
remain with their existing owners. Preparation clears none of them.
