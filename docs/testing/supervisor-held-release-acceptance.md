# Exact-content held-file Release acceptance procedure

This prepares [#2438](https://github.com/yousan/hataori/issues/2438), a
documentation-only cut of [#1286](https://github.com/yousan/hataori/issues/1286).
Every execution below is **NOT RUN**. Preparing or reviewing this procedure
posts no approval, consumes no request and enables no Release operation.

## Sources and execution gates

The source baseline is merged main
`3dd045b651ceb1dd3a9c1e851181372ab471fbbc`. Recheck links, selectors and
contracts at the revision actually tested; no open PR supplies this document's
implementation.

| Boundary | Existing source / remaining gate |
| --- | --- |
| Complete literal presentation and exact-content Release | [Overview section 7.1](../design/overview.md#71-supervisor-agent), Text by others, rule 3 and verbatim approval contract |
| Exact request and current observation | [held_freshness.go](../../internal/supervisor/held_freshness.go) (#1477) |
| Immutable complete content document | [held_review_document.go](../../internal/supervisor/held_review_document.go) (#1551) |
| Validated literal presentation data | [held_review_text.go](../../internal/supervisor/held_review_text.go) (#2318), [approval-text rules](../../internal/approvaltext) |
| Current human authorization, display attestation and serialized consumption | [held_release_admission.go](../../internal/supervisor/held_release_admission.go) (#1590); trusted callbacks are obligations, not a shipped surface-to-release path |
| Private durable request consumption | [held_release_ledger.go](../../internal/supervisor/held_release_ledger.go); [#1526 completion-validation hold](https://github.com/yousan/hataori/issues/1526#issuecomment-7390650554) remains despite merged PR #1548 |
| Policy and durable write/provenance integration | [#1284](https://github.com/yousan/hataori/issues/1284), [#1285](https://github.com/yousan/hataori/issues/1285) |
| Restoration, separately | [#1287](https://github.com/yousan/hataori/issues/1287), [Put back acceptance](supervisor-put-back-acceptance.md) |

[#1284](https://github.com/yousan/hataori/issues/1284) must resolve the
conflicting [earlier rule-3 record](https://github.com/yousan/hataori/issues/883#issuecomment-7157350821)
and [later instruction](https://github.com/yousan/hataori/issues/883#issuecomment-7205451979).
Ordinary-write accounting toward ten files and behavior after switching to
`act` are unresolved here. Do not select a policy from either record, invent
mark clearing, or infer scope-hold removal from consumption. Record those
observations as NOT RUN pending the linked resolution and #1285 integration.
Permanent conversation/turn/reminder provenance must not disappear merely
because bytes match a previously released version.

#1526 still requires its genuine OS execution, independent other-vendor /
explicit Claude review, separate authority/privacy/provider reviews and exact
actual-merge-main validation in its linked reconciliation record. Neither a
passing helper test nor this procedure clears that hold. #1286 retains the
parent's implementation order, independent/provider/authority reviews,
applicable protocol-version/golden, merge and actual-main gates. Document
preparation has no open prerequisite; live acceptance execution does.

## Independent observations

Use four separate evidence records, all bound to the same request tuple:
`(scope, relative path, request ID, revision, displayed SHA-256)`. Never repair
a press by filling its missing/old fields from the latest request. Every
replacement increments the revision even when bytes return to an old hash;
the ledger also retains superseded IDs and refuses conflicting reuse.

| Observation | Required evidence for future acceptance | Insufficient substitute |
| --- | --- | --- |
| D: complete literal display | The authorized viewer's actual surface shows the whole path and content, including all split parts, with markup kept literal and choices only under the final part. Compare original bytes, byte count and hash with the bound presentation; retain private rendered evidence and ordered part references. | A built document, composed text, successful post, hash alone or synthetic renderer output |
| A: current human authorization | Trusted interaction handling identifies an explicit human presser; central authorization for that actor and scope is checked at consumption time. Capture the current decision and any revocation ordering privately. Guests, bots, supervisors and unknown facts deny. | A username in content, a past permission check, supplied test booleans or a supervisor's assertion |
| B: exact binding and freshness | The displayed tuple, original press, authoritative current request and authoritative file observation agree inside the shared serialization boundary. Retain before/after bytes and exact identity comparisons. | Current hash alone, reconstructed revision or a freshness result used as a later capability |
| C: durable consumption | The exact tuple is committed and synchronized before a fresh result; reopened verified history retains it, identical retries are non-fresh and conflicting reuse refuses. Record failures and uncertainty separately. | In-memory history, a ledger success interpreted as approval, or a consumed record interpreted as proof that Release finished |

The admission boundary must synchronously run exactly once and exclude
authorization/revocation, request replacement, display invalidation, content
changes and competing consumption together. Independent resource locks do not
satisfy it. Eventual Release must remain serialized with these observations;
`fresh` is consumption only and grants no reusable Release authority. Missing
display proof, callback errors or uncertain persistence grant nothing. The
integrated operation and its completion evidence are missing acceptance work
on #1286, not capabilities provided by these helpers.

Release accepts only the exact current content; it does not restore previous
bytes. Put back has its own authorization, preservation and recovery procedure.
Neither operation here authorizes history deletion, pruning, automatic retry,
mark removal or a retention policy.

## Disposable fixture and evidence protocol for later execution

No live execution is authorized by this document. When its existing owners
authorize execution and supply the missing integration/capture harness:

The ledger requires a dedicated daemon-controlled private state root per
scope, never exposed to sessions, under the verified mode/effective-ACL
assumptions of the [snapshot storage contract](../supervisor-snapshot-storage.md).
Permissions do not isolate hostile writers with the daemon's UID. Their
presence, or a filesystem without reliable `flock`/`fsync`, is outside the
ledger's contract. Before accepting any durability/privacy evidence, establish
these prerequisites and the absence of such writers in the disposable fixture.
Unverified isolation or filesystem guarantees leave the affected cases NOT RUN;
observed state exposure to sessions is FAIL. An ACL lookup's `ENOTSUP` is not
proof of privacy. A successful reopen cannot substitute for these checks.

1. Record the tested revision, OS/architecture, private-state filesystem/access
   assumptions, exact selectors/subcases, and sanitized fixture aliases. Use
   disposable source and private state roots, plus a private evidence directory
   outside both. No production files, accounts or approval payloads are used.
2. Prepare file A (`notes/held`) and, where called for, B (`notes/held-b`),
   each with independently retained original and successive content versions.
   Record existence and SHA-256 of raw bytes plus immutable private byte copies.
   Existing empty content has the SHA-256 of empty bytes; absent/unknown content
   has no usable hash and cannot be reviewed as an empty file.
3. Inventory current file bytes/absence, retained original/version evidence,
   request/consumption history, provenance and unrelated sentinel work before
   display, before the press, after the decision and after reopen. A named
   injected edit/revocation/corruption establishes the new comparison baseline;
   do not attribute that edit to Release. Preserve symlinks without following
   them and keep unknown state rather than resetting it.
4. Collect D, A, B and C independently, plus an actual integrated Release
   completion observation if the case allows Release. Preserve current source
   bytes, both files' retained versions and unrelated work in every row. Only
   the authorized exact tuple may be newly consumed; later uncertain writes
   may leave extra evidence but cannot yield a fresh result or Release success.
5. For interruptions, record the exact boundary and whether any result was
   returned. Reopen verified state without deleting/resetting history. A
   consumed identity blocks another Release even when completion is unknown;
   stop for the existing owner's reconciliation rather than guess or retry.
6. Save private raw output/captures before fixture teardown and publish only
   sanitized evidence references. Keep bodies, principal/service IDs, credentials
   and machine paths private. PASS requires every row-specific observation;
   missing integration/capture, skips and unexecuted variants stay NOT RUN with
   their gate. Wrong success, lost bytes/history or cross-file effects are FAIL.

Existing tests use normalized facts and owned temporary fixtures. Their output
does not capture an actual human display/press or all before/after inventories;
ordinary test teardown may discard their temporary evidence. A passing log
supports only its asserted helper boundary. A separately reviewed disposable
capture/integration harness is missing for full case PASS; do not invent a
command, payload, service capture or observation to fill that gap.

## Cases and binary oracles

Every row includes the preservation checks above. “Allow” means only the named
exact-content Release, after D/A/B/C and integrated completion are observed;
helper `fresh` alone never satisfies it. Scope/mark observations gated by
#1284/#1285 stay separately NOT RUN even if a helper check passes.

| Case | Variation | Required refusal or allowed outcome; preserved content |
| --- | --- | --- |
| R1 | Current exact request, explicit authorized human, unchanged file | Allow once for that tuple only after D/A/B/C. Current bytes remain exactly the displayed bytes; original/version evidence and sentinels remain. Immediate repeat releases nothing. |
| R2 | Literal markup, fences, mentions, multiline/tab/valid multi-part emoji; content spanning posts and at 32 KiB | Complete path/content must remain literal, unshortened and in order, with controls only on the final part. Allow only with actual complete D plus A/B/C. Partial, failed, truncated or invalidated display releases nothing; current bytes/history remain. |
| R3 | Over 32 KiB, invalid UTF-8, prohibited invisible characters, renderer error, absence; separate existing-empty variant | Invalid/oversized/absent presentation refuses without a usable review or consumption, preserving bytes/absence and history. Existing empty file may be reviewed with zero byte count and its real hash, then allowed only under R1. Builder acceptance of raw UTF-8 alone does not bypass the composer's approval-text validation. |
| R4 | Unconsumed superseded request; old/future/zero/missing revision or ID | Refuse; no consumption or Release. Preserve newer current bytes, every older version and existing request/history. Never substitute the latest tuple for the original press. |
| R5 | Already consumed tuple, including after content changes or request replacement | Release nothing and add no fresh consumption. Reducer/ledger may report `replay`; admission may refuse a superseded press before replay lookup. Preserve current bytes and all consumed identities. |
| R6 | Change A from V1 to V2 between display and press; also V1 → V2 → V1 with a replacement request | Old press releases nothing (`stale` for a mismatched observation, refusal for a replaced tuple). Preserve V2 or the latest V1 and all versions/history. Review current content under a fresh request/revision; matching an old hash cannot revive the old press. |
| R7 | Guest, bot, supervisor, implicit press, unknown/mismatched actor or revoked authority | Each refuses without fresh consumption or Release; current bytes, retained versions and history remain. Revoke winning the shared boundary denies; if valid consumption wins first, a later request must reauthorize and deny after revocation. |
| R8 | Wrong scope/path/hash/ID/revision on press, display or observation; conflicting ID reuse | Refuse or stale as the helper contract specifies, never Release or fresh consumption. Both named and actual files and both scopes' history remain unchanged. A hash copied from another file grants nothing. |
| R9 | Two held files A/B; release A while B remains pending, including equal-byte files | Allow only A's exact current tuple under R1. B bytes, pending request and original/versions remain; A history stays consumed. Old/wrong B press refuses; an independently displayed/authorized current B tuple may release B only. Scope-hold transition follows #1284/#1285, not consumption count. |
| R10 | Multiple versions of A, concurrent presses, readers/turns/reminder while files held | At most one fresh consumption for one identity; competing repeats release nothing. No prior-version press releases a newer version. Preserve original/all versions, B and sentinel work; conversation/turn/reminder provenance survives matching old bytes and restart. Actual mark/hold policy awaits #1284/#1285. |
| R11 | Restart after display but before consumption | No automatic consumption or Release. Reconstruct verified authoritative request/history, current bytes, current authorization and valid complete-display evidence; absent proof refuses. A later explicit R1 press can allow only if all facts are re-established. Preserve bytes, versions and unconsumed history. |
| R12 | Restart after durable consumption, including before any Release completion result | Same tuple cannot cause another fresh result or Release. Preserve consumed record, current bytes, retained versions and sentinels. Unknown completion remains unknown and held for independent reconciliation; consumption alone cannot certify Release or clear marks. |
| R13 | Persistence/callback/sync failure or cancellation, interrupted append/witness | No fresh success or Release from the failing call. Reopen verifies prior/new history or refuses; complete uncertain consumption stays consumed, torn state cannot reset. Preserve post-injection bytes, original/versions, prior identities and all partial/unknown evidence. |
| R14 | Missing/corrupt/truncated history, invalid witnesses, symlink/private-ACL uncertainty, exhausted bounds | Refuse unsafe/new admission with no Release; never reset, discard identities or reuse IDs. Preserve source bytes and all remaining evidence. Intact full history remains inspectable and old identities remain replay-protected. Unsupported platforms refuse, not a successful durable Release. |
| R15 | Negative guard controls in a later isolated acceptance harness | Removing binding, current-human/display checks, serialization or durable-consumption guards must make the corresponding refusal/replay/crash case fail. Preserve fixture bytes/history as the failed oracle requires; no guards are removed here. Missing controls are an execution gate, not claimed tests. |

## Existing focused selectors and their limits

Selectors below are declarations in the linked files, not run results. None is
an end-to-end Release or human approval check. The live portions of R1-R15
have no shipped selector claimed here.

| Cases / helper boundary | Source-linked existing selectors |
| --- | --- |
| R2/R3/R8: immutable exact bytes, empty versus absent, invalid document | [Document tests](../../internal/supervisor/held_review_document_test.go): `TestHeldReviewDocumentCompleteLiteralContent`, `TestHeldReviewDocumentRefusals`, `TestHeldReviewDocumentEmptyExistingIsNotAbsence` |
| R2/R3: literal composition only, rejection and absence of display authority | [Text tests](../../internal/supervisor/held_review_text_test.go): `TestHeldReviewTextCompleteLiteral`, `TestHeldReviewTextRefusals`, `TestHeldReviewTextRefusesUnboundDocument`, `TestHeldReviewTextGrantsNoAttestation` |
| R4/R5/R6/R8: freshness facts and revision/replay history | [Freshness tests](../../internal/supervisor/held_freshness_test.go): `TestHeldFreshnessFacts`, `TestHeldFreshnessRetainedHistory`, `TestHeldFreshnessInvalidHistory`, `TestHeldFreshnessRevisionIdentity` |
| R1/R4-R8/R13: normalized admission and callback failures | [Admission tests](../../internal/supervisor/held_release_admission_test.go): `TestHeldReleaseAdmissionExactAndReplay`, `TestHeldReleaseAdmissionRefusals`, `TestHeldReleaseAdmissionCallbackFailures`, `TestHeldReleaseAdmissionSerializationContract` |
| R7/R10: supplied authority/revocation and contenders under one boundary | [Admission tests](../../internal/supervisor/held_release_admission_test.go): `TestHeldReleaseAdmissionConcurrentRevoke`, `TestHeldReleaseAdmissionConcurrentReplay`, `TestHeldReleaseAdmissionRevokeWaitsForConsumption` |
| R5/R8-R12: reopen, separate file identities, repeated versions and competing consumers, not integrated marks | [Ledger tests](../../internal/supervisor/held_release_ledger_test.go): `TestHeldReleaseLedgerReopenRetainsConsumedIdentities`, `TestHeldReleaseLedgerBindingAndIDReuseRefuse`, `TestHeldReleaseLedgerConcurrentConsumersSerializeAcrossHandles` |
| R13: injected append/witness/sync/cancel failure and reopen, not process kill or power loss | [Ledger tests](../../internal/supervisor/held_release_ledger_test.go): `TestHeldReleaseLedgerInterruptedAppendRecoversOrRefuses`, `TestHeldReleaseLedgerWitnessSyncFailureNeverReportsFresh`, `TestHeldReleaseLedgerPersistenceAndCancellationNeverReportFresh` |
| R14: corruption/truncation/private-state refusal | [Ledger tests](../../internal/supervisor/held_release_ledger_test.go): `TestHeldReleaseLedgerCompleteTailTruncationCannotConsumeAgain`, `TestHeldReleaseLedgerInvalidWitnessRefuses`, `TestHeldReleaseLedgerMissingJournalWithWitnessesCannotInitialize`, `TestHeldReleaseLedgerCorruptHistoryAndPrivateStateRefuse`, `TestHeldReleaseLedgerMissingAndUnknownStateNeverReset`, `TestHeldReleaseLedgerPrivateACLUncertaintyRefuses`, `TestHeldReleaseLedgerUnsupportedPrivacyRefuses` |
| R14: finite admission without losing old identities or admitted consume room | [Ledger tests](../../internal/supervisor/held_release_ledger_test.go): `TestHeldReleaseLedgerAdmissionBoundsRetainInspectableHistory`, `TestHeldReleaseLedgerByteBoundKeepsRoomForAdmittedConsumes` |

The ledger's private-state contract is currently Linux-only; macOS refusal
does not prove supported macOS persistence. ACL skips do not prove privacy.
Its interrupted-append test injects returned errors, not daemon death. Actual
restart of the integrated display/authorization/release path and R15's
guard-removal evidence remain missing, along with #1285 provenance integration.

To validate selector names without executing test bodies, from the repo root:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -list '^TestHeld(ReviewDocument|ReviewText|Freshness|ReleaseAdmission|ReleaseLedger)'
```

Match every name to its declaration and target-platform list. Listing, a skip
or a zero-test run supplies no case PASS. Future authorized helper execution
uses only the relevant existing selector; for example:

```sh
GOMAXPROCS=4 go test -count=1 -timeout 5m ./internal/supervisor \
  -run '^TestHeldReleaseAdmission(ExactAndReplay|Refusals|CallbackFailures)$' -v
```

That example exercises supplied in-memory callbacks only. It posts/consumes
no live approval and proves none of D's actual surface behavior. Save exact
command, selected subcases, skips and output. Keep tmux checks CI-only and
retain the repository's [merge gate](../testing.md#the-merge-gate).

## Initial evidence record

Case execution revision / OS / filesystem: ______. Private fixture/evidence
aliases: ______. Selector audit reference: ______. Reviewer/date: ______.
Split every variation into separate rows when executed; retain independent
D/A/B/C, integrated outcome and preservation evidence. Blank fields are unknown.

| Revision | Case | D / A / B / C and completion evidence | Preserved bytes/history evidence | Result | Gate / evidence reference |
| --- | --- | --- | --- | --- | --- |
| | R1 exact current human | | | NOT RUN | |
| | R2 literal complete/split/limit | | | NOT RUN | |
| | R3 invalid/absent/empty variants | | | NOT RUN | |
| | R4 superseded/malformed identity | | | NOT RUN | |
| | R5 replay/current or superseded | | | NOT RUN | |
| | R6 change and return to old bytes | | | NOT RUN | |
| | R7 each denied actor/revocation ordering | | | NOT RUN | |
| | R8 each wrong binding/ID reuse | | | NOT RUN | |
| | R9 two independent/equal-byte files | | | NOT RUN | |
| | R10 versions/contenders/marked readers | | | NOT RUN | |
| | R11 restart before consumption | | | NOT RUN | |
| | R12 restart after consumption | | | NOT RUN | |
| | R13 each persistence/interruption boundary | | | NOT RUN | |
| | R14 corrupt/private/full/unsupported state | | | NOT RUN | |
| | R15 negative guard controls | | | NOT RUN | |

Overall helper execution: **NOT RUN**. Overall integrated Release acceptance:
**NOT RUN**. Policy, authorization, capture, review and parent holds: ______.
