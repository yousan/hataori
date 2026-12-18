# Confined attachment admission and delivery acceptance

This is the offline preparation for [#2469](https://github.com/yousan/hataori/issues/2469),
a cut of [#1291](https://github.com/yousan/hataori/issues/1291).
**Nothing below has run against an integrated build; every integrated result is
NOT RUN, and every missing integration is NOT IMPLEMENTED.** Writing, reviewing
or merging this document does not complete #1291, does not deliver any file to a
confined session, and does not change any review, authorization, dependency or
acceptance gate of #1291, #1290, #889 or #891. No live file was fetched, no
agent was run and no test was changed to write it.

The real-agent proof that a confined session can read an attachment directory
without writing to it belongs to #1290 and its procedure,
[confined attachment capability](confined-attachment-capability.md). This
document reuses that procedure and does not repeat its capture steps. Delivery
stays disabled until that proof exists: the read-only profile is required
before any case here can pass.

## Inspected source baseline

All source links, identifiers, reason codes and test selectors below were
checked against merged main
**`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`**. Relative links identify files at
that baseline; before executing against a newer build, recheck them and record
the tested commit. No unmerged issue or pull request is a prerequisite for this
text. One selector is newer than the baseline:
`TestConfinedThreadAttachmentIsNamedAsSkipped` (#2957), named in C3, U1 and the
confined-skip removal check.

| Contract | Checked source |
| --- | --- |
| Files, and a file as outside text | [Overview section 7.1](../design/overview.md#71-supervisor-agent) (*Files*, *Text by others*) |
| Admission of a source's files before any fetch (#1528) | [`attachment_admission.go`](../../internal/supervisor/attachment_admission.go), [tests](../../internal/supervisor/attachment_admission_test.go) |
| Mark before first exposure (#1631) | [`attachment_delivery.go`](../../internal/supervisor/attachment_delivery.go), [tests](../../internal/supervisor/attachment_delivery_test.go) |
| Delivered and skipped notice (#1529) | [`attachment_notice.go`](../../internal/supervisor/attachment_notice.go), [tests](../../internal/supervisor/attachment_notice_test.go) |
| The conversation mark itself (#881) | [Core outside tests](../../internal/core/outside_test.go) |
| Confined sessions get no attachment today | [`resolveAttachments`](../../internal/core/attachments.go), reason code `SkipConfined` in [control attachments](../../internal/control/attachments.go) |
| Where a file is fetched | `Manager.resolve` and `read` in [attachments](../../internal/attachments/attachments.go), through `surface.AttachmentReader` in [surface](../../internal/surface/surface.go) |
| Publishable roots planner (#1481) | [`confined_file_roots.go`](../../internal/chat/confined_file_roots.go), [tests](../../internal/chat/confined_file_roots_test.go) |
| Outgoing FileRoots exclude state and attachments (#2287) | [`file_roots.go`](../../cmd/hataori/file_roots.go), [tests](../../cmd/hataori/file_roots_test.go), [mount tests](../../cmd/hataori/file_mounts_test.go) |
| Real captured Discord attachment listing | [`v10/bot/gw-12-MESSAGE_CREATE.json`](../../internal/surface/discord/testdata/v10/bot/gw-12-MESSAGE_CREATE.json), read by [`TestCapturedMessageAttachments`](../../internal/surface/discord/attachments_test.go) |
| Rendered skip reasons | [Attachment reason tests](../../internal/chat/attachment_reason_test.go) |

## Established, not implemented and gated

Keep these three apart in every record and review comment.

**Established at the baseline (source and existing tests):**

- The core resolves a confined session's attachments to skipped files with the
  reason `attachments for confined sessions are not enabled` and the code
  `attachmentreason.skip.confined`. It returns before calling the attachment
  store, so no `OpenAttachment` (fetch) happens for a confined session; an
  input that already carries a copy is refused with `nothing was sent`.
  `TestAuthorizedWorkerAttachments` ([chat tests](../../internal/chat/attachments_test.go))
  proves the zero fetch through the integrated front end: it marks a thread
  confined, sends a person's file with a counting attachment driver, and fails
  with `confined attachment fetched` if the transport is called. It does not
  assert the reason code or the absence of a path in the session's input;
  `TestConfinedThreadAttachmentIsNamedAsSkipped` (added after the baseline)
  does, for the supervisor's own thread and for a conversation.
- A confined thread's *first* input that carries copies is refused earlier, in
  the start path (`refusedInputCopies` in
  [core](../../internal/core/core.go)), with a different error than
  `nothing was sent`.
- In an ordinary thread, the front end's allowed-user gate already keeps a
  guest's, a bot's and a webhook's file from being requested at transport
  (`guest, bot or webhook attachment requested at transport` in the same test).
  That is a different gate from `planAttachmentAdmission`: it is the current
  integrated precedent for C1i, not coverage of the planner.
- `planAttachmentAdmission` is a pure, unwired planner. A file is
  fetch-eligible only when its source's actual author is a known person, bot or
  webhook with `MayAct` or `TrustedChat` known and one of them yes; every
  eligible file carries `RequiresOutsideMark`. Unknown, missing, conflicting or
  duplicate facts exclude with a named reason. A forwarder supplies no fact
  about the forwarded author.
- `DeliverResolvedAttachment` is an unwired sequencer: check the live target
  and its `ReadOnly` fact, durably mark, check again, then publish. A refused or
  uncertain mark stops before publish; a successful mark is never undone.
- `buildAttachmentNotice` is an unwired projection of delivered locations and
  skipped reasons.
- A confined thread's outgoing FileRoots is its own directory only, proved to
  share no directory with the state tree, the session's directory or its
  attachments, through links and mounts (#2287, merged).
- The conversation mark survives sleep, reopen, restart and replacement
  (`TestOutsideMarkSurvivesSleepReopenRestartAndReplacement`).

**NOT IMPLEMENTED at the baseline:**

- Wiring admission into the path that fetches: no caller turns a chat message,
  reply, history entry or forward into `attachmentSource` values, and nothing
  consumes the planner's result before `OpenAttachment`.
- A per-adapter, per-session read-only capability fact: nothing sets
  `AttachmentDeliveryState.ReadOnly`, and no adapter reports that it supports
  attachment reading for a confined session.
- Wiring `DeliverResolvedAttachment` to the store's mark and the session's
  input, and wiring `buildAttachmentNotice` to a literal renderer.
- Cross-call and restart idempotency of fetch and delivery (the helpers say so).
- An incoming-file decoder for Slack, and a committed Slack capture of an
  incoming file.

**Future execution gates (not satisfied by this document):**

- #1290's authorized real-agent evidence, per
  [confined attachment capability](confined-attachment-capability.md),
  including its rule that confinement is never relaxed to fill a gap.
- #889's context integration and #891's design gate.
- #1291's own integration, its independent, authority/privacy and provider
  reviews, and the merge-result and actual-main gates.

## Fixtures: normalized inputs and real captures

Record which kind every case uses. A normalized input never stands in for a
service capture, and a capture never stands in for an integrated run.

| Label | Kind | What it is |
| --- | --- | --- |
| N-SRC | Normalized input | `attachmentSource` values built from `admittedAttachmentSource()` in the admission tests: client, account, channel, message, kind, actual author and its `MayAct`/`TrustedChat` facts, file IDs |
| N-DEL | Normalized input | `attachmentDeliveryFixture()`: target scope `scope`, thread 1, session 2, conversation `own:3`; one resolved file with an absolute path |
| N-ROOT | Normalized input | `newFileRootsFixture`: confined thread 1 (session 1) with a state file and an attachment, ordinary thread 2 (session 2) |
| C-DSC | Real committed capture | Discord `v10/bot/gw-12-MESSAGE_CREATE.json` with one listed attachment, and `v10/person/gw-08`/`gw-11` with none |
| C-SLK | Real committed capture | None exists for an incoming Slack file: every Slack row is NOT IMPLEMENTED |
| L-ATT | Live fixture (future) | One synthetic picture, posted by each author kind below in a disposable thread, under #1290's and #1291's authorization only |

Author and source labels for every admission case:

| Label | Actual author of the source | Expected admission |
| --- | --- | --- |
| P-ALLOW | Person who may act in the scope | Eligible, marked |
| P-TRUST | Person listed in `trusted_chat`, may not act | Eligible, marked |
| P-GUEST | Person who may neither act nor is trusted | `actual author is not allowed or trusted` |
| B-SAMEID | Bot or webhook whose ID equals P-ALLOW's | `actual author is not allowed or trusted` |
| B-TRUST | Bot or webhook listed in `trusted_chat` | Eligible, marked |
| U-AUTHOR | Missing or unknown author or author kind | `missing or invalid actual author` |
| U-TRUST | Unknown `MayAct` or `TrustedChat`, or a bot with may-act | `missing or invalid authority facts` |
| S-REPLY, S-HIST | Reply or history source by P-GUEST, inside P-ALLOW's message | Excluded by its own author |
| S-FWD | Forward whose original author is not independently established | `missing or invalid actual author` |
| S-CONFLICT | The same source supplied twice with different facts | `conflicting source authority facts`, earlier files included |
| S-DUP | The same source and file ID supplied twice | `duplicate source/message/file identity` |

## Observers

| Observer | What it counts | Available at the baseline |
| --- | --- | --- |
| O-FETCH | `OpenAttachment` calls on a counting `surface.AttachmentReader`, per file address | Integrated for a person's file in a confined thread (0): `TestAuthorizedWorkerAttachments`, and `TestConfinedThreadAttachmentIsNamedAsSkipped` for the supervisor's own thread and a conversation. Per-author and per-source counts, and any count for an eligible file, are NOT IMPLEMENTED |
| O-HTTP | Requests a fake attachment host received, as `TestAttachmentHostAndRedirectBoundary` records | For the Discord reader only |
| O-ORDER | The order of `Current`, `Mark`, `Publish` calls | `TestAttachmentDeliveryMarkBeforePublish` |
| O-MARK | Whether the store holds the conversation's outside mark, across restart | `internal/core/outside_test.go` for text; not for a file (NOT IMPLEMENTED) |
| O-SESSION | Every path, byte and descriptor the agent's input carries, and the agent's tool results | Fake agent only; the real agent is #1290's |
| O-ROOTS | The roots `confinedFileRoots` returns and whether a private path lies under them | `cmd/hataori/file_roots_test.go` |

## Criterion map

Every #1291 criterion, with its fixture, trigger, binary outcome and observer.
"Helper" means an existing unit test of an unwired helper; "integrated" means
the daemon's real path with a fake surface and a fake agent, which does not
exist yet.

| # | #1291 criterion | Fixture | Trigger | Binary outcome (PASS when) | Observer | Status |
| --- | --- | --- | --- | --- | --- | --- |
| C1 | Only allowed/trusted authors' files are fetched | N-SRC, every author/source label | `planAttachmentAdmission` | Exactly the P-ALLOW, P-TRUST and B-TRUST files are eligible; every other file has its named reason | Planner result | Helper: covered |
| C1i | …in the integrated path | C-DSC, then L-ATT | A message by each label, to a confined thread | O-FETCH and O-HTTP are 0 for every excluded file, and 1 per eligible file | O-FETCH, O-HTTP | NOT IMPLEMENTED (the allowed-user gate's precedent for ordinary threads is noted under Established; it is a different gate) |
| C2 | Any delivered file stores the conversation mark first | N-DEL | `DeliverResolvedAttachment` | Order is `current, mark, current, publish`; no publish without a nil mark | O-ORDER | Helper: covered |
| C2i | …in the integrated path, across restart | N-DEL wired to the store | Deliver, kill the daemon between mark and publish, restart | The mark is in the store before the session sees any path or byte; after restart the conversation is still marked and the file is not delivered twice | O-MARK, O-SESSION | NOT IMPLEMENTED |
| C3 | An unsupported adapter skips with a reason | Confined session of any adapter at the baseline | A message with one file | The file is listed as skipped with `attachmentreason.skip.confined`; O-FETCH is 0; O-SESSION has no path | O-FETCH, O-SESSION | Integrated: covered for a person's files in the supervisor's own thread and in a conversation by `TestConfinedThreadAttachmentIsNamedAsSkipped` (skip code and reason, no path, the file and reason named in the agent's text, 0 fetches, the turn finishes); the 0 fetch also by `TestAuthorizedWorkerAttachments` |
| C3c | …per adapter, once one is supported | Codex confined (no read tool) beside a supported adapter | As C3 | The unsupported adapter skips with a reason naming the missing capability; the supported one proceeds only with a verified read-only fact | O-SESSION | NOT IMPLEMENTED |
| C4 | FileRoots excludes attachments/state from outgoing confined files | N-ROOT | `confinedFileRoots` | Roots are only the scope's directory; the state file and the attachment are under none; every overlapping or unproved directory is refused | O-ROOTS | Covered by #2287 |
| C5 | Adversarial author/source and restart tests fail if fetch authorization, mark-before-delivery or root exclusion is removed | All of the above | The removal checks below | Each removal turns its named test red | `go test` result | Helper and roots: covered; integrated: NOT IMPLEMENTED |

## Admission cases: refusal before fetch

Each case supplies one source with one file, by its label, and observes the
planner result and, once wired, O-FETCH. Request counts are the binary
evidence: an excluded file has exactly zero fetches, not a fetch followed by a
discard.

| Case | Source | Planner reason | Fetch count (integrated) | Existing helper selector |
| --- | --- | --- | --- | --- |
| A1 | P-ALLOW current | none, `RequiresOutsideMark` | 1 | `TestAttachmentAdmissionAuthorFacts/current_permitted` |
| A2 | P-TRUST current | none, marked | 1 | `TestAttachmentAdmissionAuthorFacts/trusted_person` |
| A3 | P-GUEST reply | not allowed or trusted | 0 | `TestAttachmentAdmissionAuthorFacts/reply_uses_its_author` |
| A4 | P-GUEST history | not allowed or trusted | 0 | `TestAttachmentAdmissionAuthorFacts/history_uses_its_author` |
| A5 | B-SAMEID bot, webhook | not allowed or trusted | 0 | `…/bot_with_same_permitted_person_ID`, `…/webhook_with_same_permitted_person_ID` |
| A6 | B-TRUST bot, webhook | none, marked | 1 | `…/explicitly_trusted_bot`, `…/explicitly_trusted_webhook` |
| A7 | U-AUTHOR | missing or invalid actual author | 0 | `…/missing_actual_author`, `…/omitted_author_kind`, `…/unknown_author_kind` |
| A8 | U-TRUST | missing or invalid authority facts | 0 | `…/missing_may-act_despite_trust`, `…/missing_trust_despite_may-act`, `…/bot_cannot_have_human_may-act` |
| A9 | S-FWD by P-ALLOW of an unknown author | missing or invalid actual author | 0 | `TestAttachmentAdmissionForwarderDoesNotAuthorizeOriginal` |
| A10 | S-CONFLICT | conflicting facts, earlier files too | 0 | `TestAttachmentAdmissionConflictsInvalidateEarlierFiles` |
| A11 | S-DUP | duplicate identity | 1 for the first, 0 for the repeat | `TestAttachmentAdmissionExactDedupOrderAndReplay` |
| A12 | Missing source identity or file ID | invalid source, missing file | 0 | `…/missing_client` … `…/missing_file` |

## Mark and exposure cases

No file path, byte or descriptor reaches a session before the durable mark.
Each case records O-ORDER and O-SESSION; once wired, also O-MARK.

| Case | Trigger | Binary outcome | Existing helper selector |
| --- | --- | --- | --- |
| M1 | Ordinary delivery | `current, mark, current, publish`; publish sees the exact target and file | `TestAttachmentDeliveryMarkBeforePublish` |
| M2 | Mark refused | `ErrAttachmentDeliveryMark`; 0 publishes | `TestAttachmentDeliveryMarkerOutcomes/mark_refusal` |
| M3 | Mark uncertain (error naming a path) | `ErrAttachmentDeliveryMark`, sanitized; 0 publishes | `TestAttachmentDeliveryMarkerOutcomes/mark_error` |
| M4 | Cancelled before entry, during mark | No publish; a completed mark is kept | `…/cancel_before_entry`, `…/cancel_during_mark` |
| M5 | Publish fails | Its error returned; mark kept; no retry | `…/publish_failure` |
| M6 | Target or conversation replaced at publish | Publish guard refuses; nothing exposed; mark kept | `TestAttachmentDeliveryPublishGuardRefusalKeepsMark/target` |
| M7 | Read-only capability withdrawn at publish | As M6 | `TestAttachmentDeliveryPublishGuardRefusalKeepsMark/capability` |
| M8 | Unverified input facts: missing or mismatched target, not authorized, not verified, already skipped, missing, relative or unclean path, missing callback | `ErrAttachmentDeliveryFacts`; no callback runs | `TestAttachmentDeliveryRefusesUnverifiedFacts` |
| M8b | Live state differs before or after the mark: target, `ReadOnly` false, observation error, cancellation | Refused; 0 publishes; a mark made before the change is kept | `TestAttachmentDeliveryFailures` |
| M9 | Session replaced by `again` between mark and publish (new conversation key) | The old target's mark stays; the new conversation gets nothing until its own mark | NOT IMPLEMENTED (integrated) |
| M10 | Daemon restart between mark and publish | Mark present after restart; file not exposed to the replacement unless delivered again under its own mark; no second fetch | NOT IMPLEMENTED (integrated) |
| M11 | Capability changes while the session sleeps and resumes | Delivery after resume re-reads the capability; a withdrawn one skips with a reason | NOT IMPLEMENTED (integrated) |

## Unsupported adapters

An adapter without a verified read-only attachment capability skips each file
with a named reason and is never given a path. At the baseline that is every
adapter, through the core's `SkipConfined` branch.

| Case | Adapter | Expected | Status |
| --- | --- | --- | --- |
| U1 | Claude Code, confined, no verified capability | Skipped, `attachmentreason.skip.confined`; 0 fetches; no path in the input | The skip code, the reason in the session's input, the absence of a path and 0 fetches for a person's files are covered by `TestConfinedThreadAttachmentIsNamedAsSkipped` (fake agent; adapter-independent core branch). Per-author sources for a confined thread are NOT IMPLEMENTED |
| U2 | Codex, confined (no tool that reads a file) | As U1; once per-adapter capability exists, a reason naming the adapter's missing capability | NOT IMPLEMENTED |
| U3 | Any adapter on a remote worker | Skipped, `attachmentreason.skip.remote` | Existing core branch; not a #1291 case, recorded for contrast |

The rendered reason text for every code is covered by
`TestAttachmentReasonRendersEveryCode`; that test proves the text, not the skip.

## Private roots, separately from input delivery

Outgoing FileRoots and incoming delivery are different boundaries; passing one
says nothing about the other. The root exclusion reuses #2287's coverage:

| Case | Selector | Fails if |
| --- | --- | --- |
| R1 | `TestConfinedThreadFileRootsHoldNoSessionState` | The state file or the attachment lies under a confined thread's roots |
| R2 | `TestConfinedFileRootsRefuseOverlapsAndUnprovedDirectories` | A directory that is, holds, lies in or links to the session's directory, its attachments, another session's directory or the state tree is accepted |
| R3 | `TestConfinedFileRootsRefuseAPrivateDirectoryThroughAMount` | A private directory bind-mounted below the thread's directory is accepted |
| R4 | `TestConfinedFileRootsRefuseSessionsOutsideTheStateTree`, `TestConfinedFileRootsRefuseWithoutAStateTree` | A sessions directory outside the proved state tree, or a missing state tree, is accepted |
| R5 | `TestOrdinaryThreadFileRootsAreUnchanged` | Ordinary threads lose their workspace or session directory (regression guard, not exclusion) |
| R6 | `TestConfinedFileRootsPrivateAliasesCannotAcquirePurpose`, `TestConfinedFileRootsUnknownAndInconsistentFactsRefuse` | The planner publishes a private alias or an unproved identity |

## Which assertion fails when a guard is removed

| Guard removed | Change to make, locally, in a throwaway tree | Assertion that fails |
| --- | --- | --- |
| Fetch authorization | Make `attachmentSource.exclusion` return `""` after the identity checks | `TestAttachmentAdmissionAuthorFacts` (A3–A8: `got … want` with a reason), `TestAttachmentAdmissionForwarderDoesNotAuthorizeOriginal` |
| Fetch authorization, integrated | Bypass the (future) admission call before `OpenAttachment` | C1i's fetch count for an excluded file is 1, not 0: NOT IMPLEMENTED |
| Mark before delivery | Move `cb.Mark` after `cb.Publish`, or drop it | `TestAttachmentDeliveryMarkBeforePublish` (`publish preceded durable mark or changed the destination/file`), `TestAttachmentDeliveryMarkerOutcomes/mark_refusal` (`publish without exact mark`) |
| Mark before delivery, integrated | Publish to the session before the store's mark commits | C2i and M10: NOT IMPLEMENTED |
| Read-only capability check | Ignore `state.ReadOnly` | `TestAttachmentDeliveryFailures/before_mark/capability` and `…/after_mark/capability` (`refused state was published`) |
| Root exclusion | Return `dir` from `confinedFileRoots` without the private identities | `TestConfinedFileRootsRefuseOverlapsAndUnprovedDirectories`, `TestConfinedFileRootsRefuseAPrivateDirectoryThroughAMount` |
| Confined skip | Remove the `confined` branch of `resolveAttachments` | `TestConfinedThreadAttachmentIsNamedAsSkipped` (`confined attachment opened 2 times`; it also asserts the reason code, the reason in the input and the absence of a path), `TestAuthorizedWorkerAttachments` (`confined attachment fetched`) |

Run a removal check only in a disposable local tree and never commit it. A
test that still passes with its guard removed is recorded as FAIL for C5.

## Existing exact selectors

These run with fakes only and are not evidence for any integrated or live case:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -run '^(TestAttachmentAdmission|TestAttachmentDelivery|TestAttachmentNotice)' -count=1
GOMAXPROCS=4 go test ./internal/core -run '^TestOutsideMark' -count=1
GOMAXPROCS=4 go test ./internal/chat -run '^(TestConfinedFileRoots|TestOrdinaryFileRootsBypassConfinedPlanner|TestAttachmentReason)' -count=1
GOMAXPROCS=4 go test ./internal/chat -run '^(TestAuthorizedWorkerAttachments|TestConfinedThreadAttachmentIsNamedAsSkipped)$' -count=1
GOMAXPROCS=4 go test ./cmd/hataori -run '^(TestConfinedThreadFileRootsHoldNoSessionState|TestOrdinaryThreadFileRootsAreUnchanged|TestConfinedFileRoots)' -count=1
GOMAXPROCS=4 go test ./internal/surface/discord -run '^(TestCapturedMessageAttachments|TestAttachmentHostAndRedirectBoundary)$' -count=1
```

## Missing integrated checks

Each needs #1291's integration first; none is added here.

- C1i: fetch counts per author/source label through a counting reader, with a
  fake surface, for a confined thread.
- C2i, M9, M10: mark-before-exposure through the store, with a daemon restart
  and a session replacement between mark and publish.
- C3, U1: per-author sources for a confined thread. The skip code, the
  reason in the session's input, no path and the zero fetch for a person's
  files are covered by `TestConfinedThreadAttachmentIsNamedAsSkipped`.
- C3c, U2, M11: a per-adapter capability fact, and its withdrawal.
- The notice (#1529) shown in the session's input for delivered and skipped
  files, through a real literal renderer.
- Slack incoming files: a decoder and a committed real capture.

## Blank evidence record

Leave every field empty until an authorized run. Status values are
PASS / FAIL / NOT RUN; a case whose code does not exist is NOT IMPLEMENTED.
No row asserts a result.

| Run metadata | Record |
| --- | --- |
| Tested commit; modified state | |
| OS/platform; hataori version; agent and CLI version | |
| #1290 evidence reference (read-only profile shown) | |
| Surface and capture kind (normalized, committed capture, live) | |
| Authorization reference and cleanup owner (sanitized) | |
| Sanitized evidence locations | |

| Case | Fixture | Expected | Actual | Status | Evidence location |
| --- | --- | --- | --- | --- | --- |
| C1 admission by author/source | N-SRC | As A1–A12 | | NOT RUN | |
| C1i fetch counts | C-DSC, L-ATT | 0 per excluded, 1 per eligible | | NOT RUN | |
| C2 mark order | N-DEL | `current, mark, current, publish` | | NOT RUN | |
| C2i mark across restart | store | Mark before exposure; no double delivery | | NOT RUN | |
| C3 unsupported adapter skip | confined session | Named reason; 0 fetches; no path | | NOT RUN | |
| C3c per-adapter capability | Codex, supported adapter | Reason names the capability | | NOT RUN | |
| C4 root exclusion | N-ROOT | R1–R6 | | NOT RUN | |
| C5 removal checks | all | Each removal turns its test red | | NOT RUN | |
| M1–M8b helper sequencing | N-DEL | As listed | | NOT RUN | |
| M9 session replacement | store | Old mark kept; new target unmarked gets nothing | | NOT RUN | |
| M10 restart | store | Mark present; no exposure without it | | NOT RUN | |
| M11 capability change | store | Withdrawn capability skips with a reason | | NOT RUN | |
| U1–U2 adapters | confined sessions | As listed | | NOT RUN | |
| Real-agent read-only profile (#1290) | L-ATT | Per the capability procedure | | NOT RUN | |

## Handoff

This documentation-only change touches no Go package. Its review checks the
links, the identifiers, reason codes and selectors above against the named
baseline. #1290's authorized real-agent evidence gate is unchanged: no case here
passes on fakes alone, and no live fetch, agent run or capture may be made for
this preparation. The landing owner applies the existing
[merge gate](../testing.md#the-merge-gate) and required reviews; this child
supplies a mapping and a blank record, not acceptance of #1291.
