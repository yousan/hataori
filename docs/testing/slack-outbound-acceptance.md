# Slack outbound reconciliation and pacing acceptance

This is the documentation-only preparation for
[#2485](https://github.com/yousan/hataori/issues/2485), part of
[#1274](https://github.com/yousan/hataori/issues/1274) and
[#343](https://github.com/yousan/hataori/issues/343). **Every acceptance
observation and negative control below is NOT RUN.** This document adds no
fixture, test, runtime code or configuration, enables nothing and completes
neither parent. It maps #1274's criteria to merged sources, captured wire
records and existing focused checks, and says what a future local replay must
observe.

## Inspected revision and sources

Paths, symbols, test selectors and capture files were checked against merged
main **`215269334d8a4ceddb08d47ab16748641340004b`**. Issue states were checked on
2026-12-14. Relative links refer to that revision; recheck them at the tested
commit. Open-issue text supplies requirements, not implemented behavior.

| Contract | Source |
| --- | --- |
| Outbound posts, edits, deletes, metadata recovery, Retry-After | [#1274](https://github.com/yousan/hataori/issues/1274) criteria; [#343](https://github.com/yousan/hataori/issues/343) |
| Settled decisions 1 (Markdown block, `text` as notification, 12,000-character split) and 2 (outbox key in `metadata`, read before a post the driver cannot vouch for) | [#337 decisions](https://github.com/yousan/hataori/issues/337), maintainer decision of 2026-11-19 |
| Driver calls: post, edit, delete; the driver splits long text; one outbox with per-route pacing | [Overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver), [section 2.2](../design/overview.md#22-bug-issues-by-cause) |
| Slack facts: no repeat-safe key, `metadata` readable by workspace members, 12,000 Markdown characters, about one post per second per channel | [Overview section 8, Slack](../design/overview.md#after-phase-1), [Appendix B, 2026-11-19](../design/overview.md#documentation-read-on-2026-11-19) |
| Wire evidence and its gaps | [Capture ledger](../../internal/surface/slack/testdata/README.md) (#341, PR #1128) |

Merged normalized helpers and their focused checks (offline; no wire decoding):

| Helper | Focused tests (existing, `internal/surface/slack`) |
| --- | --- |
| [markdown.go](../../internal/surface/slack/markdown.go) `formatMarkdown` | `TestFormatMarkdown` |
| [post_content.go](../../internal/surface/slack/post_content.go) `buildPostContent` | `TestBuildPostContent`, `TestBuildPostContentRefusesWholeBuild` |
| [delivery_identity.go](../../internal/surface/slack/delivery_identity.go) `encodeDeliveryMetadata`, `deliveryMetadataKey`, `deliveryPlanner` | `TestDeliveryMetadata`, `TestDeliveryUncertainResultsRequireFreshReconciliation`, `TestDeliveryHistoryIdentityAndCompleteness`, `TestDeliveryAbandonedAttemptAndAuthoritativeNoMatch` |
| [delivery_executor.go](../../internal/surface/slack/delivery_executor.go) `deliveryExecutor.deliver` | `TestDeliveryExecutorLostPostReplyReconcilesBeforeAnotherWrite`, `TestDeliveryExecutorUnconfirmedPostRequiresReconciliation`, `TestDeliveryExecutorRejectsUncertainHistory`, `TestDeliveryExecutorTicketsExecuteOnce` |
| [post_parts_executor.go](../../internal/surface/slack/post_parts_executor.go) `deliverPostParts` | `TestDeliverPostPartsInOrder`, `TestDeliverPostPartsStopsAtMiddlePart`, `TestDeliverPostPartsReconcilesUncertainPart` |
| [message_mutation.go](../../internal/surface/slack/message_mutation.go) `mutateMessage` | `TestMutateMessageConfirmedSuccess`, `TestMutateMessageAlreadyGone`, `TestMutateMessageUncertainIsNotSuccess` |
| [paced_call.go](../../internal/surface/slack/paced_call.go) `callPaced`, [pacer.go](../../internal/surface/slack/pacer.go) `pacer` | `TestPacedCallUncertainWritesNeverRetry`, `TestPacedCallRateLimitDelaysSharedMethodBeforeRetry`, `TestPacedCallLastRateLimitStillDelaysOtherCalls`, `TestPacerChannels`, `TestPacerMethodRetry` |
| [history_reader.go](../../internal/surface/slack/history_reader.go) `readHistory` | `TestReadHistoryBoundsAndContinuation`; returns `surface.Inbound`, not delivery metadata |

These checks use synthetic normalized values. They are **existing focused
checks, not acceptance evidence**: none reads a capture or a wire payload.

**NOT IMPLEMENTED at this revision** (each is future integration evidence for
#1274, not added here): a `chat.postMessage`/`chat.update`/`chat.delete`
request encoder and response decoder; a decoder from history/replies pages to
`deliveryHistory` (authenticated own-app candidates and their metadata keys);
an `ok=false`/HTTP 429 classifier into `pacedAttempt` with Retry-After; the
wiring of `callPaced` around those calls; a registered Slack driver; a local
Web API replay server. No Slack selector in [cmd/hataori](../../cmd/hataori/main.go)
exists. #342 integration remains #1274's dependency.

## Capture inventory

Captures are under `internal/surface/slack/testdata/captures/`; `bot` is
`bot-2026-11-28`, `formats` is `formats-2026-11-28`. They were recorded with
plain HTTP, not `slack-go/slack`. The test metadata uses
`event_type=hataori_test`, not the driver's `hataori_outbox`.

| ID | Scenario | Captured files | Status |
| --- | --- | --- | --- |
| W-CH | Channel post, `text` only | `bot/00006-post-text.json`, own-post event `bot/00008-envelope.json` | CAPTURED |
| W-TH | Thread posts with `thread_ts`, three in sequence | `bot/00015-`, `00018-`, `00021-post-thread-*.json`; events `00017`, `00020`, `00023` | CAPTURED |
| W-MD | `markdown` block with distinct `text` fallback, channel and thread | `bot/00009-post-markdown.json`; `formats/00012-format-channel-markdown.json`, `formats/00024-format-thread-markdown.json` | CAPTURED |
| W-META | `metadata` echoed in the post response and own-post event, channel and thread | `bot/00012-post-metadata.json`, `bot/00014-envelope.json`; `formats/00015-`, `00027-format-*-metadata.json`, `formats/00016-`, `00028-envelope.json` | CAPTURED |
| W-HIST | Channel history pages with `include_all_metadata=true`, metadata present on the channel metadata post | `bot/00032-`, `00033-history-*.json`; `formats/00035-` to `00037-format-history-*.json` | CAPTURED |
| W-REPL | Thread replies pages with `include_all_metadata=true`, `limit=2` and cursor | `bot/00030-`, `00031-replies-*.json`; `formats/00033-`, `00034-format-replies-*.json` | CAPTURED; incomplete (below) |
| W-LONG | 12,001-character Markdown refused, `msg_too_long` | `bot/00064-overlong-markdown.json` | CAPTURED |
| W-EDIT | `chat.update` of an own post | `bot/00024-update.json`; 30-call loop `bot/00065-` to `00150-rate-update-*.json` | CAPTURED |
| W-DEL | `chat.delete`, then the same message again: `message_not_found` | `bot/00036-post-delete-target.json`, `bot/00037-delete-1.json`, `bot/00038-delete-2.json` | CAPTURED |
| W-COMBO | One request carrying a `markdown` block, `text`, `metadata` and `thread_ts` together | none | **MISSING** |
| W-OUTBOX | `event_type=hataori_outbox` round trip | none | **MISSING** |
| W-DUP | Two own-app messages with the same key (ambiguous history) | none | **MISSING** |
| W-EDIT-GONE | `chat.update` of a deleted message | none | **MISSING** |
| W-429 | `ratelimited`/HTTP 429 with `Retry-After` for any method | none; `bot/00151-rate-result.json` records `hit_rate_limit=false` over 30 updates | **MISSING** |
| W-CONTEND | Concurrent posts to one channel (burst/contention ordering) | none | **MISSING** |
| W-PRE | Complete channel history read before a metadata post, then the same read after it | none; every captured history read follows the metadata post (`bot/00012` before `00032`/`00033`, `formats/00015` before `00035`–`00037`) | **MISSING** |

**Observed thread-replies gap.** In both runs the root's `reply_count` exceeds
the replies returned across all cursor pages: `bot` reports 3 and returns 2
(the reply posted by `00021` is absent), `formats` reports 4 and returns 3
(the metadata reply posted by `00027` is absent, although its own event
`00028` carried the metadata). The ledger's open question about metadata reads
stays open: these pages do **not** establish that a replies read is complete,
so thread-conversation reconciliation has no captured authoritative no-match.
Channel history in both runs returned every channel post made before the read
(3 in `bot`, 5 in `formats`), including the channel metadata post with its
`metadata`; that is one observation per run, not a completeness guarantee. Do
not repair, merge or reorder pages to make them complete.

A MISSING scenario stays MISSING: never build its request or response from
helper output, struct literals or documentation examples. Combining fields from
separate captures into W-COMBO is such a derivation and is not allowed.

## Criteria map

Each row is one requirement. "Pass" is the only passing observation; anything
else, including a missing prerequisite, is FAIL or NOT RUN. Evidence IDs refer
to the blank record at the end.

| ID | Requirement and source | Capture | Future replay observation: pass / fail | Evidence |
| --- | --- | --- | --- | --- |
| O1 | Channel post: the request names the conversation's channel and no `thread_ts` (#1274 AC1; section 5.2) | W-CH, W-MD, W-META | Pass: each recorded `chat.postMessage` for a channel conversation has exactly that `channel` and no `thread_ts`. Fail: any other channel or a `thread_ts` | E-O1 |
| O2 | Thread post: `thread_ts` is the conversation's thread (#1274 AC1; section 8) | W-TH | Pass: every part of a thread post carries the same `channel` and `thread_ts`. Fail: any part without it or with another | E-O2 |
| O3 | Bounded, ordered Markdown parts: each part one `markdown` block of at most 12,000 characters; parts concatenate to the input in order; recorded requests follow part order (#337 decision 1; `TestFormatMarkdown`, `TestDeliverPostPartsInOrder`) | W-MD, W-LONG | Pass: for a 12,001-character input, two requests in order, every block ≤ 12,000 characters, concatenation equals the input, and no request is refused like W-LONG. Fail: any longer block, a reorder, a lost or changed byte | E-O3 |
| O4 | Notification fallback distinct from content: `text` is the notification (≤ 4,000 characters, a prefix of that part), never a substitute for the block (#337 decision 1; `TestBuildPostContent`) | W-MD | Pass: each request has both `text` and the `markdown` block; `text` is the part's prefix of at most 4,000 characters; the block holds the full part. Fail: the block missing, the content only in `text`, or `text` longer | E-O4 |
| O5 | Metadata is the outbox key only: `{"event_type":"hataori_outbox","event_payload":{"key":K}}`, no user text (#337 decision 2; `TestDeliveryMetadata`) | W-META; W-OUTBOX **MISSING** | Pass: every post's `metadata` equals that object with the part's own key; no other payload field; no substring of the message text in it. Fail: any extra field, text, or a key shared by two parts | E-O5 |
| O6 | Combined request shape accepted by the service | W-COMBO **MISSING** | NOT RUN until captured; no replay may assume the service accepts the combination | E-O6 |
| R1 | Lost response, same key, exactly one resulting post (#1274 AC2; `TestDeliveryExecutorLostPostReplyReconcilesBeforeAnotherWrite`) | W-META, W-HIST; W-PRE **MISSING** | NOT RUN until W-PRE is captured: a fresh executor reads history before its first post, and no captured read shows the key absent before the post. Do not remove the post from a captured page, or substitute a different key into one read, to make that absence. Future pass: one complete no-match read, the first `chat.postMessage` with its response withheld, then for the repeat with the same key one read whose complete pages contain that post, **no** second `chat.postMessage`, and the post's captured `ts` returned. Fail: two posts, success without the second read, or success from an incomplete read | E-R1 |
| R2 | New key posts once (#1274 AC2) | W-HIST, W-META | Pass: a key absent from a complete captured history yields exactly one read, then exactly one `chat.postMessage`, then success with its `ts`. Fail: zero or two posts | E-R2 |
| R3 | Incomplete history is not a recovery (#1274 AC2; `deliveryHistory.Complete`; `TestDeliveryExecutorRejectsUncertainHistory`) | W-REPL (incomplete) | Pass: replaying the thread replies pages above, the delivery returns not-confirmed, records **zero** `chat.postMessage` and no reference. Fail: a post, or a reported success | E-R3 |
| R4 | Ambiguous history is not a recovery (`TestDeliveryHistoryIdentityAndCompleteness`) | W-DUP **MISSING** | NOT RUN until captured; the focused check is not wire evidence. Future pass: complete pages holding two own messages with the delivery's key yield not-confirmed, **zero** `chat.postMessage` and no reference. Fail: a post, a returned reference (either message), or a reported success | E-R4 |
| R5 | An uncertain write is never counted or retried (`callPaced` with `pacedWrite`; `TestPacedCallUncertainWritesNeverRetry`, `TestDeliverPostPartsReconcilesUncertainPart`) | W-META | Pass: after a withheld response or transport error, the call reports not-confirmed and the next write for that key is preceded by a read; no automatic second `chat.postMessage`. Fail: a retry without a read, or success reported | E-R5 |
| M1 | Edit applies to one exact message (#1274 AC1; `TestMutateMessageConfirmedSuccess`) | W-EDIT | Pass: one `chat.update` with the reference's `channel` and `ts`; the captured `ok=true` response is reported applied. Fail: another `ts`, a second call, or failure | E-M1 |
| M2 | Delete applies to one exact message | W-DEL `00037` | Pass: one `chat.delete` with `channel`/`ts`; `ok=true` reported applied | E-M2 |
| M3 | Already-deleted succeeds for a delete (#1274 AC1; `TestMutateMessageAlreadyGone`) | W-DEL `00038` | Pass: `message_not_found` on delete returns success with no further call. Fail: an error or a retry | E-M3 |
| M4 | Edit of a gone message reports gone | W-EDIT-GONE **MISSING** | NOT RUN until captured; `surface.ErrGone` mapping is a focused check only | E-M4 |
| P1 | Per-method Retry-After: a 429 for a method delays every later call of that method by its `Retry-After`, then retries the refused call (#1274 AC3; `TestPacedCallRateLimitDelaysSharedMethodBeforeRetry`, `TestPacerMethodRetry`) | W-429 **MISSING** | NOT RUN until captured; no fabricated 429 response or header. Future pass: after the captured 429 for method A, no request of A (any channel) starts before its `Retry-After` has elapsed; the rate-limited call is then repeated once (a confirmed rate-limited write may repeat; an uncertain one may not, R5); calls of other methods are not delayed by it. Fail: any A request inside the delay, no repeat or more than one, or another method held back | E-P1 |
| P2 | Per-channel ordering and spacing: posts to one channel (any thread) are admitted at least the post interval apart and recorded in part order (#1274 AC3; `TestPacerChannels`, `TestPacedCallIndependentChannelsKeepPostSpacing`) | W-TH (sequential only); W-CONTEND **MISSING** | Pass with W-TH only: request start times are ≥ 1 s apart and `ts` increase in request order. Contention ordering NOT RUN until captured. The recorder's own spacing (about 1.4 s) is not pacer evidence | E-P2 |
| P3 | Recovery is load-bearing (#1274 AC3) | as R1 | See control NC-R1 | E-NC |

## Future local replay procedure

This is a contract for the later #1274 integration test, not an existing
helper or command. There is **no execution command** at this revision.

1. Serve only loopback, test-owned endpoints. The server answers each expected
   method from the named capture file, with recorded substitutions of IDs,
   `ts`, the key value and `event_type`; it fails on an unexpected method,
   destination, or an unconsumed scripted response. No live Slack, token,
   provider endpoint or user configuration.
2. Record every completed request in order with a monotonic time. Counts are
   evaluated after a drain barrier covering pending deliveries and the server,
   never at the first matching request.
3. A "withheld response" records the request, then closes the connection
   without the captured body. It is the only allowed change to a captured
   exchange, and it is listed in the substitution manifest.
4. Run R1, R2, R3 and R5 each in a fresh executor and server. M1–M3 use their
   own server script. Bound each case to 30 seconds.
5. Record versions: tested commit, Go/OS, driver library and version, capture
   paths and substitution manifest.

## Named negative controls

Each uses the same fixture as its positive case in a disposable candidate with
only the named behavior removed; record the mutation and both heads, restore,
and rerun. A compile error, missing capture or unrelated failure is not proof.
None is made by this document.

| ID | Behavior removed | Required failure |
| --- | --- | --- |
| NC-R1 | Skip the reconciliation read on a repeat of an unconfirmed key | R1 records two `chat.postMessage` |
| NC-R3 | Treat a replies chain with no further cursor as `Complete` | R3 records a post or reports success |
| NC-R5 | Let `callPaced` retry uncertain writes | R5 records a second `chat.postMessage` without a read |
| NC-O4 | Put the full part into `text` and drop the block | O4 fails |
| NC-O5 | Add message text to `event_payload` | O5 fails |
| NC-M3 | Report `message_not_found` on delete as an error | M3 fails |
| NC-P2 | Omit the channel key from post admission | P2 spacing fails |

## Outside this document

File uploads ([#1275](https://github.com/yousan/hataori/issues/1275)), live
Slack proof ([#1303](https://github.com/yousan/hataori/issues/1303),
[#1304](https://github.com/yousan/hataori/issues/1304)), the driver connection
and inbound gate ([#342](https://github.com/yousan/hataori/issues/342)) and the
remaining capture acceptance ([#341](https://github.com/yousan/hataori/issues/341))
are not covered here. Capturing a MISSING scenario needs its own authorized,
bounded run under #341's procedure.

## Blank revision-bound record

Fill one record per attempt. Status is PASS, FAIL or NOT RUN; a missing
prerequisite stays NOT RUN with its reason.

- Tested commit: —
- Base / inspected revision: `215269334d8a4ceddb08d47ab16748641340004b`
- Go / OS / driver library: —
- Capture paths and substitution manifest: —

| Evidence | Requirement | Status | Observed requests / result | Negative control | Restored run |
| --- | --- | --- | --- | --- | --- |
| E-O1 | O1 channel post | NOT RUN | — | — | — |
| E-O2 | O2 thread post | NOT RUN | — | — | — |
| E-O3 | O3 ordered bounded parts | NOT RUN | — | — | — |
| E-O4 | O4 notification fallback | NOT RUN | — | NC-O4 NOT RUN | NOT RUN |
| E-O5 | O5 metadata key only | NOT RUN | — | NC-O5 NOT RUN | NOT RUN |
| E-O6 | O6 combined shape | NOT RUN (W-COMBO MISSING) | — | — | — |
| E-R1 | R1 lost response, same key | NOT RUN (W-PRE MISSING) | — | NC-R1 NOT RUN | NOT RUN |
| E-R2 | R2 new key | NOT RUN | — | — | — |
| E-R3 | R3 incomplete history | NOT RUN | — | NC-R3 NOT RUN | NOT RUN |
| E-R4 | R4 ambiguous history | NOT RUN (W-DUP MISSING) | — | — | — |
| E-R5 | R5 uncertain write | NOT RUN | — | NC-R5 NOT RUN | NOT RUN |
| E-M1 | M1 edit | NOT RUN | — | — | — |
| E-M2 | M2 delete | NOT RUN | — | — | — |
| E-M3 | M3 already deleted | NOT RUN | — | NC-M3 NOT RUN | NOT RUN |
| E-M4 | M4 edit of gone message | NOT RUN (W-EDIT-GONE MISSING) | — | — | — |
| E-P1 | P1 Retry-After | NOT RUN (W-429 MISSING) | — | — | — |
| E-P2 | P2 channel ordering | NOT RUN (W-CONTEND MISSING for contention) | — | NC-P2 NOT RUN | NOT RUN |
| E-NC | Recovery is load-bearing | NOT RUN (needs R1; W-PRE MISSING) | — | NC-R1 NOT RUN | NOT RUN |

## Validation and delivery boundary

For this document: relative links and symbol/test names were checked against
the inspected revision, and the thread-replies counts were read from the
captures; `gofmt -l .`, `go vet ./...` and `git diff --check` apply. No Go
package changed, so no runtime test runs for it. Docs-only CI skips are not
Linux/macOS runtime passes ([merge gate](../testing.md#the-merge-gate)).
#1274's criteria, recorded decisions, owners, #342 dependency, authority and
provider reviews, merge-result and actual-main gates are unchanged. This
document is not execution evidence and claims no parent completion.
