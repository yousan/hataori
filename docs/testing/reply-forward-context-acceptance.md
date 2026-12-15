# Reply and forwarded-context acceptance

Preparation for [#2452](https://github.com/yousan/hataori/issues/2452), a
documentation-only cut of [#889](https://github.com/yousan/hataori/issues/889).
**All execution results are NOT RUN.** This procedure enables no feature and
supplies no service capture or parent acceptance evidence.

## Inspected sources and execution gates

Source inspection used merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Revalidate source paths, test
names and integration availability at the tested revision before execution.

| Source | Established boundary |
| --- | --- |
| [Overview 7.1](../design/overview.md#71-supervisor-agent), *What comes with a message* and *Text by others*; [#889](https://github.com/yousan/hataori/issues/889) | Required quoting, withholding, own-post references, bounds and conversation marks; requirements are not proof |
| [Reference planner](../../internal/supervisor/reference_plan.go) | Selects normalized recent/reply/forward facts without reading or delivering bodies; exact conversation/message identities deduplicate replies |
| [Reference resolver](../../internal/supervisor/reference_resolution.go) | Authorizes and reads only a missing explicit reply; supplied facts cause no additional read; transport failures remain errors |
| [Source materializer](../../internal/supervisor/reference_materialization.go) | Produces bounded source records from the same normalized snapshot; no trust policy, quoting, accepted-input persistence, marking or delivery |
| [History interface](../../internal/surface/history.go) | `HistoryMessage`, `MessageReader`, `ReplyTo`, `Forwarded`, `Own` and remote file metadata; no accepted-context persistence API |
| [#888](https://github.com/yousan/hataori/issues/888), [PR #1129](https://github.com/yousan/hataori/pull/1129) | Retained text-policy and durable accepted-context/cursor/provenance handoff; open PR code is not merged-main implementation |
| [Merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md) | Existing reviews, final-head and actual-main gates remain |

The merged helper cuts are [#1451](https://github.com/yousan/hataori/issues/1451),
[#1550](https://github.com/yousan/hataori/issues/1550) and
[#2317](https://github.com/yousan/hataori/issues/2317). Their normalized inputs
are **synthetic domain records, not real service/API captures**. They do not
establish service normalization, delivered prompt text or durable marks.

At this baseline reply/forward delivery with durable accepted context and
mark-before-delivery integration is **NOT IMPLEMENTED**. All integrated cases
below are **NOT RUN**. Before running them, the parent owner must identify
merged implementations of the #888/#1129 handoff, including the accepted
context/cursor and #881–883 provenance/marking dependencies, and the actual
observation points. Preserve original acceptance, owner decisions and required
independent, authority/privacy and Claude reviews. A helper pass clears none
of these gates. Do not guess a persistence API, event field, command or schema.

This procedure is limited to reply/forward provenance. It does not repeat
[#2376](https://github.com/yousan/hataori/issues/2376)'s
[two-conversation memory and worker-return acceptance](supervisor-conversations-acceptance.md).
Ordinary worker threads receive neither reply nor forward context under #889;
files belong to #891, not this procedure.

## Fixture and observations

Later execution uses only an authorized disposable fixture, with no real work
or production root/configuration. Record platform, service/driver version,
agent/fake-agent version, model if applicable, autonomy mode, config digest,
tested build commit and dirty state. Use separate fresh conversations for cases
that require an initially unmarked conversation. Run conversation cases in a
public chat thread of the scope's own channel, and repeat reply/forward cases
in the supervisor's own thread. A permitted person's call triggers each case;
the guest's target text is context, not an authorized call by that guest.

Use labels PERSON (permitted human), GUEST (neither permitted nor in `trusted_chat`), OWN (supervisor's own thread),
CHAT (conversation), SELF-POST and WORKER-POST (posts of the driver's account),
TARGET, CALL, FORWARD-0 and FORWARD-1. Keep a private mapping between service
references, daemon thread numbers, agent conversations and wake keys. These
are distinct identities. Record known own-post provenance independently of
body text, display name or the service thread ID. Publish aliases consistently,
including labelled substitutes for daemon thread numbers.

Use unique harmless synthetic marker strings for each body, omitted suffix,
forward and preview. Preserve the exact source byte lengths and UTF-8 encoding.
Real service execution must retain genuine, scrubbed request/response captures;
do not fabricate a service payload from helper records. Required observations:

- Transport request ledger, with authorized exact reply reads and an observation
  window ending after delivery/refusal; observe unexpected preview/file/URL
  access at the transport boundary, not just the agent's account of it.
- Complete agent-bound context and input at every delivery path, plus plugin
  input-hook observations, input events and relevant daemon logs. Compare
  marker counts, headings, quoted lines and omission references. Under #888
  context precedes the message and is not copied into the input event; that
  event retains the message and references for included/withheld context.
- Durable accepted-context, cursor, provenance and conversation/turn mark
  observations tied to the same accepted input. The final integration owner
  must supply supported fixture instrumentation and failure/pause points.
  These are **proposed observations, NOT IMPLEMENTED here**, not a new API.

An agent saying it saw or did not see a marker is insufficient. Missing
instrumentation leaves the case NOT RUN. An observed forbidden disclosure,
duplicate or delivery before a successful durable mark is FAIL. Observe within
a recorded deadline; attach raw evidence privately and scrub tokens, IDs,
names, unrelated text, hostnames and local absolute paths before publication.

## Requirement-to-observation matrix

Execute each listed variant separately and record its result. PASS requires
every stated positive and negative observation; any contrary observation is
FAIL. All rows currently have implementation status **NOT IMPLEMENTED** for
integrated delivery and execution status **NOT RUN**. Helper coverage is listed
separately below, never substituted for these observations.

| Case / requirement | Setup and action | Binary expected result and evidence |
| --- | --- | --- |
| R1 — #889 criterion 1, old reply | Use a permitted person's TARGET under `propose`, before more than 20 later messages and outside the first-call recent window. PERSON replies with CALL. Repeat in CHAT and OWN. | Exact TARGET body is delivered once within its bound despite age; reference ledger and complete agent input agree. Only the missing explicit reply is additionally read after exact authorization. |
| R2 — #889 criterion 1, already included | Under `propose`, place a permitted person's TARGET among selected context messages; reply to it. Repeat with the same normalized fact supplied as both recent context and explicit resolution. | One body/source reference for TARGET, marked as the reply; no second service read. Identity uses conversation plus message ID, not message ID alone. |
| R3 — #889 criterion 2, own/worker post | Reply separately to SELF-POST and WORKER-POST, each with independently known daemon thread provenance and a distinctive body/embedded forward marker. | Context names the correct daemon thread number and gives none of either post's body or embedded forward text. The number is not guessed from the service thread ID or body. Compare delivery/event/log evidence for body leaks. |
| R4 — unknown own-post provenance | Reply to an own-account post with no known originating daemon thread. | Explicit withholding and zero body; no invented thread number. Planner/materializer withholding is not evidence of completed prompt-policy integration. |
| R5 — deleted / inaccessible | Delete TARGET before the reply is resolved; separately make it unreadable to the bot. Also exercise a transport error distinctly. | Context identifies deleted versus unreadable references without stale body. A transport error is an error, never fabricated deletion or successful context; no partial text escapes a refused resolution. Preserve normalized outcome and transport evidence. |
| R6 — each 4-KB source bound | Under `propose` (separately `watch`), reply to a permitted person's oversized TARGET and include two inline forwarded snapshots with distinct oversized markers. Repeat with empty, exactly 4096-byte, 4097-byte and multi-byte UTF-8 boundary bodies. | Each selected reply/forward source body is at most 4096 bytes, a valid UTF-8 maximal prefix, with truncation distinguished from complete/empty content; omitted suffix markers never arrive. Bounds apply separately to each source, before quoting/headings; do not infer an aggregate delivery budget from this helper. Parent total-context selection/omission limits still apply. |
| R7 — forward author unknown | PERSON forwards text as FORWARD-0/1, including when the forwarding person is trusted; repeat forwarding-account kinds in helper records. Inspect forwards of the trigger and selected recent/reply sources. | Each forward has unknown original author and outside provenance regardless of sender. Containing post reference/time do not become an invented original author/time. Trigger forwards occur once even when the trigger also appears in recent facts. |
| R8 — #889 criterion 3, act withholding | In a fresh `act` fixture, PERSON forwards a unique marker. Repeat a guest-authored reply target and in OWN. | No outside body marker appears in any agent-bound context/input, plugin hook, input event or log. Heading/reference records withholding by ID and size without body. A trusted forwarding sender does not make the original forward trusted. |
| R9 — #889 criterion 3, propose quoting/mark | In a fresh `propose` conversation, PERSON forwards a multi-line marker with heading/name/wake/quote-end lookalikes, control/invisible characters and Unicode line ends. Repeat with a guest reply target; retain `watch` as a separate inherited-policy variant. | Included outside text is quoted on every logical line, controls/invisibles removed, with daemon-owned attribution/time rather than untrusted display names. It cannot forge headings/instructions. Correct source provenance and durable mark precede all delivery (Q1); no event body duplication. |
| R10 — #889 criterion 4, own-thread guest reply | PERSON replies in OWN to GUEST's TARGET under `propose`, using a fresh unmarked own-thread agent conversation. | TARGET is quoted and delivered once, with that agent conversation and turn durably marked before delivery. Resume/restart does not clear it (Q3). A later unrelated own-thread wake is independently unmarked (Q4). |
| R11 — no embed/preview fetch | Under `propose`, use GUEST's TARGET, with GUEST absent from `trusted_chat` and permitted people. Include a service embed/preview, file metadata, literal URL and nested reply; CALL replies only to TARGET, which is absent from supplied/recent facts. Put unique sentinels inside preview/file bodies, not their names. Observe the transport. | The only additional reference-induced read is the authorized missing explicit reply; distinguish it from normal recent-history reads. No recursive reply, embed, preview, URL or file download for this ineligible file author; no preview/file body marker in selected source records or delivered reference context. File metadata or an explicit omission reason from #891 is not body disclosure; authorized attachment handling remains outside this case. Inline forwarded text is not a URL fetch. |
| R12 — excluded ordinary threads | Supply equivalent reply/forward content in an ordinary worker thread. | No supplemental reply/forward context is fetched or delivered by this feature; CALL's own text remains input. This is a scope check, not #2376's worker-return exercise. |

For R6, give other sources small bodies or run variants separately when the
parent's total-context bound would otherwise exclude the measured source.
Materialization must use the exact normalized snapshot that produced the plan.
It can reject changed identities/attribution/selection, but a text-only edit or
same-count forward reorder is not detectable from the plan: do not claim
content-version binding or refetch a different snapshot to satisfy the case.

## Sequencing matrix — retained integration proof

The pause/failure/restart points below describe required evidence, not callable
hooks. All four checks are **NOT IMPLEMENTED / NOT RUN** at this baseline.
Execution waits for the released accepted-context and mark contract.

| Case | Setup / action | Observation required for PASS; otherwise FAIL |
| --- | --- | --- |
| Q1 — durable mark before any context | Use R9/R10. Pause immediately before the first agent/plugin delivery boundary after accepting the input; inspect committed state independently. Then allow delivery. | Durable accepted source references and the mark with attribution are already committed for the exact agent conversation/turn before the first context byte can be observed. Correlate commit, boundary and delivery ordering; timestamps alone and a final marked state do not prove it. An atomic accepted-context transaction or released equivalent must establish this ordering. |
| Q2 — failed mark gives no text | In a disposable fixture inject failure of the durable mark commit for an accepted outside source; observe every delivery path through terminal refusal. | Zero source text reaches agent, plugin hooks or other context consumers; no successful/partial delivery after mark failure. Preserve failure and transport/delivery ledgers, without logging the withheld marker. A retry is a separate observation and cannot hide the first failure. |
| Q3 — restart retention | After Q1's durable acceptance/mark and before delivery, restart only the fixture daemon, then allow recovery. Separately resume/restart after successful delivery. | Accepted source snapshot/references and conversation mark/provenance survive. Recovery gives the correct bounded quoted context without duplicate consumed input/context; after delivery a resume/restart retains the mark. Record pre-stop committed state, recovered state, cursor/consumption and complete delivery counts; no in-memory-only claim. |
| Q4 — unrelated later own-thread wake | Complete R10, then trigger an authorized unrelated OWN wake with a different wake key and no earlier exchange, outside text or held-file scope mark. | Earlier own-thread agent conversation stays marked; the separate later wake conversation/turn is unmarked. Correlate distinct conversation identities and wake keys with daemon state and turn observations. Do not reuse the marked conversation or clear its mark to obtain this result. |

## Existing pure helper coverage

These are actual test function names in the inspected revision. Each tests
synthetic normalized facts, not service captures or the integrated cases above.
No test was executed as part of preparing this blank acceptance record.

| File | Actual selectors | Limited observation |
| --- | --- | --- |
| [Planner tests](../../internal/supervisor/reference_plan_test.go) | `TestReferencePlanOldReplyAndDeduplication`, `TestReferencePlanConversationIdentity` | R1/R2 selection, deduplication and identity; no delivery or 20-message service fetch |
| [Planner tests](../../internal/supervisor/reference_plan_test.go) | `TestReferencePlanOwnPosts`, `TestReferencePlanForwardsAlwaysOutside`, `TestReferencePlanResolutionStates` | R3–R5/R7 provenance, text-free own references and availability states |
| [Planner tests](../../internal/supervisor/reference_plan_test.go) | `TestReferencePlanRefusesMissingAndConflictingFacts` | Rejects malformed/conflicting facts without partial plan |
| [Resolver tests](../../internal/supervisor/reference_resolution_test.go) | `TestReferenceResolutionOneAuthorizedRead`, `TestReferenceResolutionNoReadsForSuppliedContext` | R1/R2/R11 one exact authorized read or zero callbacks; not real transport evidence |
| [Resolver tests](../../internal/supervisor/reference_resolution_test.go) | `TestReferenceResolutionOutcomesAndExactBinding`, `TestReferenceResolutionRefusalFailureAndCancellation`, `TestReferenceResolutionOwnPostPlanning` | R3–R5 outcomes, own provenance and refusal without partial plan |
| [Materializer tests](../../internal/supervisor/reference_materialization_test.go) | `TestReferenceMaterializationExactSourcesAndOrder`, `TestReferenceMaterializationByteBound` | R2/R6/R11 exact selected bodies, ordering and per-source UTF-8 byte bounds |
| [Materializer tests](../../internal/supervisor/reference_materialization_test.go) | `TestReferenceMaterializationOmittedBodies`, `TestReferenceMaterializationForwardsAlwaysOutside`, `TestReferenceMaterializationRefusesPartialResults` | R3–R7 omitted bodies, unknown forward authors and rejection without partial records |
| Missing integrated delivery tests — **NOT IMPLEMENTED** | No existing selector claimed | R1–R12 actual context, quoting/withholding and Q1–Q4 durable sequencing: **NOT RUN** |

For later helper-only verification, this existing selector matches precisely
the three groups above (repository root, no live provider or tmux):

```sh
GOMAXPROCS=4 go test ./internal/supervisor -run '^TestReference(Plan|Resolution|Materialization)' -count=1
```

A passing run is recorded as helper evidence only. It cannot change an
integrated row below from NOT RUN to PASS.

## Blank execution record

Duplicate rows for each variant/platform/mode. Fill the actual tested revision
and fixture versions even when they differ from the inspected source baseline.
Leave observed result/evidence blank until execution; record the exact gate
for a blocked case. Allowed statuses are PASS / FAIL / NOT RUN. Preparing or
reviewing this document leaves all statuses NOT RUN.

| Case | Tested revision | Fixture / platform / versions / mode | Action | Expected result | Observed result | Evidence | Status |
| --- | --- | --- | --- | --- | --- | --- | --- |
| R1 | — | — | Old-target reply | Once despite age | — | — | NOT RUN |
| R2 | — | — | Already-selected reply | Once, no extra read | — | — | NOT RUN |
| R3 | — | — | Own/worker post replies | Correct thread number, no body | — | — | NOT RUN |
| R4 | — | — | Unknown own provenance | Withheld, no guessed number | — | — | NOT RUN |
| R5 | — | — | Deleted/unreadable/error | Exact outcome, no leaked body | — | — | NOT RUN |
| R6 | — | — | Each source boundary | Valid UTF-8 prefix ≤4096 bytes | — | — | NOT RUN |
| R7 | — | — | Forward provenance | Unknown author, outside, once | — | — | NOT RUN |
| R8 | — | — | Act outside sources | Marker absent, withholding reference | — | — | NOT RUN |
| R9 | — | — | Propose/watch sources | Quoted, sanitized, marked first | — | — | NOT RUN |
| R10 | — | — | OWN guest-target reply | Own conversation marked, later wake separate | — | — | NOT RUN |
| R11 | — | — | Embed/preview/nested source | No additional fetch/body | — | — | NOT RUN |
| R12 | — | — | Ordinary thread | No supplemental reference context | — | — | NOT RUN |
| Q1 | — | — | Pause before first delivery | Durable mark already committed | — | — | NOT RUN |
| Q2 | — | — | Fail mark commit | Zero text delivered | — | — | NOT RUN |
| Q3 | — | — | Restart before/after delivery | Retained state, no duplicate consumption | — | — | NOT RUN |
| Q4 | — | — | Independent later OWN wake | Earlier marked, later unmarked | — | — | NOT RUN |
| Helper run | — | — | Selector above | Pure helper assertions only | — | — | NOT RUN |

Execution owner records the observation deadline and fixture cleanup owner.
Stop only processes started by that execution and retain private raw evidence
until scrubbed copies are verified. Clean up only labelled disposable fixtures
after checking for uncollected work; do not reset/remove another session's
directory. Record cleanup separately from acceptance results. Parent completion
still requires execution evidence, its retained reviews, merge gates and
actual-main validation; this blank document satisfies none of those.
