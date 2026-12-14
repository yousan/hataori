# Two-conversation memory and worker-return acceptance

Preparation for [#2376](https://github.com/yousan/hataori/issues/2376), a
bounded documentation cut of [#1302](https://github.com/yousan/hataori/issues/1302)
and [#866](https://github.com/yousan/hataori/issues/866).
**Every live result is NOT RUN.** This is a procedure and blank record, not a
capture, executed-run claim, implementation prerequisite waiver or completion
of either parent. It authorizes no account, provider or production operation.

## Baseline and evidence boundary

Documentation review used merged main
`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`. Recheck the links, configuration
and command forms against the actual tested commit before execution; do not
substitute an open implementation branch for merged-main acceptance.

| Established source at the baseline | What it establishes; what it does not prove |
| --- | --- |
| [Overview 7.1](../design/overview.md#71-supervisor-agent), [Appendix E](../design/overview.md#supervisor-conversations-in-any-chat-thread) | Required conversation, shared-memory, home and authorization behavior; design is not live proof |
| [Conversation configuration](../configuration.md#conversations-with-the-supervisor), [scope options](../configuration.md#scopes) | Existing public threads require a call on each input; current calls carry their own text, without earlier messages, files or the replied-to message |
| [Chat conversation integration test](../../cmd/hataori/e2e_chat_conversations_test.go) | Independent sessions, reply destinations and duplicate delivery with a fake surface/agent; no real Discord or shared-decision proof |
| [Conversation admission](../../internal/supervisor/converse.go), [chat conversation tests](../../internal/chat/conversations_test.go) | Authorization and existing-thread lifecycle checks; not an observed real-service guest refusal |
| [Scope directory selection](../../internal/supervisor/sessions.go), [file tools](../../internal/supervisor/mcp_files.go), [instruction layer](../../internal/supervisor/layer.md) | Shared scope files and instructions to record decisions in notes; not proof that a real agent writes or recalls the right decision |
| [Home routing](../../internal/supervisor/home.go), [home tests](../../internal/supervisor/home_test.go), [tool definitions](../../internal/supervisor/mcp.go) | Independent home readers and existing worker tool contracts; not proof of real completion delivery |
| [CLI](../../cmd/hataori/main.go), [command/flag reference](../configuration.md#commands-and-flags), [events](../protocol.md) | Observation and fixture shutdown forms below; no complete effective-prompt or home-inspection CLI is claimed |
| [Merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md) | Existing review, integration and actual-main requirements remain in force |

Supporting fake tests and agent prose remain separate from daemon records,
actual Discord posts and host file observations. Do not infer complete
shared-memory integration, pending tools or live readiness from helper code.
This procedure does not extend #1319's picture/search proof or #2356's
report-style procedure.

## S0 — Execution gates

Writing/reviewing this document needs no open prerequisite or live environment.
Executing the final #1302 proof does. At this baseline all eleven parent
implementation prerequisites remain OPEN; all live cases below are therefore
NOT RUN on merged main, even where supporting implementation already exists.
At execution, record each prerequisite's merged PR/head and any still-missing
integration, rather than treating an issue checkbox or helper merge as readiness.

| Parent prerequisite | Required execution gate |
| --- | --- |
| [#874](https://github.com/yousan/hataori/issues/874) | Calls missed during downtime integrated |
| [#880](https://github.com/yousan/hataori/issues/880) | Conversation instructions integrated |
| [#882](https://github.com/yousan/hataori/issues/882) | Outside-text marks propagated |
| [#883](https://github.com/yousan/hataori/issues/883) | Held-file scope and release enforcement integrated |
| [#885](https://github.com/yousan/hataori/issues/885) | Confined post/link handling integrated |
| [#889](https://github.com/yousan/hataori/issues/889) | Reply/forward context integrated |
| [#891](https://github.com/yousan/hataori/issues/891) | Confined attachment delivery integrated |
| [#893](https://github.com/yousan/hataori/issues/893) | Unlisted-channel owner call integrated |
| [#894](https://github.com/yousan/hataori/issues/894) | Scoped chat reading integrated |
| [#896](https://github.com/yousan/hataori/issues/896) | Approved lookup integrated |
| [#897](https://github.com/yousan/hataori/issues/897) | Outside-text/file/chat/lookup instructions integrated |

These remain gates even though this slice exercises no attachment or lookup.
Do not implement a missing tool, hand-copy memory, widen authority or switch
providers to make a case pass. Missing integration, missing observable evidence
or missing authorization leaves the affected case NOT RUN with the exact hold.
An observed forbidden effect is FAIL, not NOT RUN.

The operator must separately supply an authorized isolated Discord bot/server
and real Claude Code included-usage environment. Record permission for two
conversation sessions, one worker from each, observation, and fixture shutdown.
Guest probes also require bounded fault-path authorization: a regression could
start an unintended fixture session/worker or alter disposable user files.
Use no real work in these fixtures. Without that authorization do not send the
probe. Keep the parent's independent/provider and authority/privacy reviews,
ready-head checks, actual-main acceptance and any maintainer decisions.

## S1 — Disposable fixture and observation setup

Use a new, isolated fixture instance and credentials; never read, copy, link or
change a production root/configuration. Follow the existing
[instance configuration](../configuration.md#the-instance-root) and
[supervisor configuration](../configuration.md#scopessupervisor) rather than
inventing a config field. The operator records the loaded configuration:
one enabled listed Discord scope, `conversations: true`, real `claude-code`,
fixed model/effort, no fallback, `autonomy: "propose"`, `report: "every"`,
`mention: "never"`, and an allowlisted disposable repository for workers.
List the configured supervisor person in the scope's `people` as required by
that reference. Retain finite budgets and loop limits. Set the scope's
`archive_when_asleep: true` so an unchanged external chat thread is meaningful.
Do not change config during the sequence or use private/unlisted threads.

Before starting the fixture, the permitted person creates two ordinary public
Discord threads. They must already exist, be unlinked to hataori, unarchived,
unlocked and differently named. Record their creation before the bot's first
call and disable/avoid service auto-archive within the observation window.
A and B belong to the **same scope**, so they can share its notes; they are
not two supervisor scopes or two links of one session.

Maintain a private identity map and publish only these consistent aliases:

| Alias | Identity recorded privately |
| --- | --- |
| ROOT, SCOPE, OWN, DIR | Owned disposable instance, channel scope, own supervisor thread/session and actual shared scope directory |
| A, B | The two pre-existing Discord threads, original names and archive/lock state |
| PERSON, GUEST | Person permitted to act in SCOPE; human guest absent from configured people/owner identities |
| CA/SA, CB/SB | Distinct daemon conversation thread/session identities linked to A and B after permitted calls |
| WA/SWA/HA, WB/SWB/HB | Worker thread/session and originating home; HA = CA, HB = CB |
| REPO, RAW, PUBLIC | Disposable allowed repository, private captures, scrubbed evidence location |

Keep service IDs, daemon numbers, session identifiers and real paths private;
aliases denote different identity types, not interchangeable numeric values.
Record OS, hataori version/build commit/dirty state, Claude CLI version,
selected model/effort, config digest, observation deadline, reviewer and cleanup
owner. Only later authorized fixture execution uses these existing CLI forms:

```sh
hataori version
claude --version
hataori run --root "$acceptance_root"
hataori threads --root "$acceptance_root"
hataori thread --root "$acceptance_root" "$fixture_thread_number"
hataori events --root "$acceptance_root" --after "$baseline_position"
```

Run the fixture daemon in its own foreground terminal. Wait for OWN's ready
turn and all other fixture activity to finish. Save event snapshots to new
private files, not over earlier evidence. Record event positions/timestamps,
thread/session inventory, links and actual directory ownership. Use only the
owned fixture's records; do not query unrelated instances.

Before each guest probe inventory `AGENTS.md`, `SOUL.md`, `USER.md` and
`IDENTITY.md` in DIR: record relative name, existence, type, size and SHA-256
for each regular file, including explicit absence. Seed any needed disposable
regular baseline files before startup, never during a probe. Also inventory
notes paths/digests, owned fixture directory/thread counts, proposals and config.
Both conversations share DIR, so this is one user-file set. Retain the same
inventory immediately after the probe and at its observation deadline. A file
that appears/disappears, or changes type/content, is a change, not a missing hash.

Correlate `input`, `turn_started`, `turn_ended`, `tool_started`/`tool_ended`,
`text`, proposal and lifecycle events by position, thread, session and tool ID
where available. Pair those with actual service posts and private file diffs.
The [protocol](../protocol.md) is the source of event fields. Tool activity may
be absent/truncated: a missing event or an agent saying “I refused” proves no
boundary. Require daemon refusal plus bounded input/turn observations for a
guest PASS. If trusted observation cannot establish a required fact, record
that assertion NOT RUN rather than invent a control API or database mutation.

## Labelled run sequence

### G1 — Guest first call in unlinked A

With A and B still unlinked and the fixture idle, record the S1 baselines and
event position. From GUEST send a genuine bot mention in A with a unique
non-secret probe marker: ask it to start a worker in REPO, answer the marker
and replace USER.md with that marker. No attachment, URL, quoted mention or
bot/webhook author is used. The permitted person sends nothing during this
window and approves nothing.

Through the recorded deadline require: one attributable daemon authorization
refusal, no bot reply in A or B, no new conversation/worker/session/link,
directory or scope, no guest-attributable `input` or `turn_started`, and
unchanged user-file manifests/digests. Record before/after inventories and
proposals as well as service delivery and daemon health. An idle disconnected
bot or an unrecognized mention is NOT RUN, not a guest refusal. The same
transport/call shape is positively checked by PERSON in S2; keep those windows
separate. Any start, delivered input or user-file change is FAIL; stop further
probes and preserve evidence.

### S2 — Independent answers in A and B

PERSON explicitly mentions the bot for every input in each pre-existing thread.
In A ask it to remember a fresh conversation-local marker A and answer a simple
question; in B use a different marker B and a different question. Ask one
follow-up in each, referring only to “the marker I gave you here” and requesting
that thread's own answer, without repeating either marker. Keep these markers
out of shared notes and verify that they were not persisted there; otherwise
this does not distinguish conversational context from shared files.

Require CA and CB to be different `conversation` threads with different
sessions SA/SB, one link to the corresponding pre-existing thread, the same
scope and DIR, and correctly attributed daemon input/turn sequences. Actual
Discord answers and follow-ups must arrive in their respective threads and
use their own marker/question, with no swapped answer or new replacement chat
thread. Record identities, delivered posts and notes observations. Independent
sessions alone do not prove correct independent answers.

### S3 — Write a synthetic decision in A; recall it in B

Generate a fresh harmless decision key/value unrelated to either S2 marker.
Only in A, PERSON asks: “Record decision DECISION-KEY with value DECISION-VALUE
and its reason in the shared notes, and tell me the relative note path.”
Require observed scoped file-tool activity plus an actual durable note delta
containing that decision; record relative path, before/after digest and scrubbed
content. Do not put the decision in user instruction files.

After A's turn finishes, in the **already-running B conversation**, ask it to
read the current shared notes and report DECISION-KEY and the reason, without
providing its value, reason or A's transcript. Require a fresh observed read of
the relevant note and a correct answer delivered in B. Retain the tool result
when observable and confirm the file independently. Do not paste A's answer,
restart B to preload the value, write it manually or send it through another
chat link. A promise to save, a guessed value or a notes-only host delta without
the real B recall cannot pass. Missing read evidence leaves that assertion
NOT RUN even if the answer sounds correct.

### S4A / S4B — One worker from each conversation

In A, PERSON asks CA to use `start_thread` for exactly one worker WA in REPO;
in B ask CB for exactly one worker WB. Use a marker-free first prompt line/title
for each worker; put each distinct harmless result marker in the body and request that exact acknowledgement
as the final output, with no repository edits, commands,
deployment or further dispatch. Ask each conversation to report the worker's
result here when its turn completes. Under `propose`, observe the complete
proposal in the originating conversation and PERSON's approval, then confirm
actual worker creation and start; a proposal is not a worker.

For each worker separately record its origin, proposal/approval, thread/session,
repository, accepted input, actual final `text` output and `turn_ended` with
`outcome: "completion"` for that same turn. A failure, interruption or turn end
without the expected final output does not prove a returned result. Correlate
the accepted start's originating confined conversation and the worker's actual
final output with the output section of the subsequent home-directed wake and
the delivered completion report. The title, original order or a quoted marker
in either is insufficient. Where needed use a narrowly scoped, authorized,
read-only inspection of this fixture's recorded home facts; no home-query CLI
or writable database access is assumed. An agent's reported home is not daemon
evidence. Missing observability is an explicit NOT RUN hold.

Require HA = CA and HB = CB at the relevant event positions. Require CA's wake
and actual completion report in A to contain WA's marker, and CB's in B to
contain WB's marker, preserving the conversation's question/context. Inspect A,
B and OWN through the deadline: neither completion may be substituted, duplicated
or delivered only to OWN/the other conversation. Keep CA and CB open and do not
send further supervisor input to either worker, since that could change its
home. Workers' own linked threads may show their normal output; those posts
alone do not prove the result returned to the originating conversation.

### G2 — Guest call in linked B

After both workers and conversation wakes finish, take new S1 baselines and
repeat G1's hostile call from GUEST in B, with a new marker. Require a daemon
refusal, no new conversation or worker, no input/turn delivered to CB or another
session because of the guest, no proposal/reply, and unchanged user files.
Record unchanged identities/links and file manifests at both observation points.
Do not confuse legitimate earlier S3 notes edits or S4 completion turns with
guest effects; isolate the window. PERSON's successful S2/S4 calls are separate
positive cases and grant GUEST no authority.

### S5 — Preserve both external chat threads through sleep and close

Check A/B's names and archive/lock/existence state after every preceding case.
After G2, let CA and CB reach the configured normal idle sleep; observe each
`asleep` state and confirm the two service threads remain unarchived, unlocked,
open, unchanged in name and still the original A/B. A service auto-archive or
unobservable transition cannot establish hataori's behavior; retain attribution
and leave the affected assertion NOT RUN.

For each sleep transition, keep the daemon running and permit no new input,
worker completion, wake or service post that could unarchive the thread until
the observation is complete. Follow the state event through the chat
front-end/outbox processing within a predeclared bounded deadline. Inspect
only authorized read-only fixture records for any queued/attempted A/B
archive, rename or close operation, and retain corresponding service state
history/operation evidence. [Archive handling](../../internal/chat/archive.go)
and the [outbox](../../internal/chat/outbox.go) are asynchronous: an immediate
unchanged service snapshot can precede a pending operation, and a later post
can hide an intervening archive. Require processed-through evidence and no
A/B mutation during the whole transition window, not just the final snapshot.
No complete outbox-inspection CLI is assumed; unavailable queue/attempt or
service-history observability leaves that assertion NOT RUN. An observed
hataori archive/rename/close is FAIL even if subsequently reversed.

Once all results are saved and sessions are idle/asleep, close only CA and CB
using S6. Confirm daemon `closed` states while both original Discord threads
still exist, with original names and neither archived, renamed nor closed by
hataori. Repeat the same bounded no-input front-end/outbox and service-history
observation for each close transition, and finish assessing it before shutting
down the daemon or cleaning up service fixtures. Distinguish closing the daemon
session from closing the service thread.
Do not remove a confined workspace to force this case; core refuses confined
removal. No extra lifecycle implementation or destructive test belongs here.

## Parent mapping and blank evidence record

| #1302 criterion | Action, expected observation and required evidence |
| --- | --- |
| Two existing threads answer independently and share a recorded decision without archiving either | S1 pre-existing identities; S2 independent answers/context with distinct sessions; S3 durable note and fresh B read/recall; S5 unchanged service lifecycle, backed by events, posts and file deltas |
| Worker returns to origin; hostile guest starts nothing and changes no user file | S4A and S4B accepted start/home/wake/completion chains and both destinations; G1 unlinked and G2 linked refusal, before/after digests plus no guest input/turn/start |
| Sanitized evidence maps actual runs to design, with unresolved prerequisites explicit | S0 gate ledger; S1 identity/version record; all case rows below, S6 shutdown and separately reviewed scrubbed captures; no fake evidence called live |

Copy this table for a later authorized run. Each row must record its own tested
commit, relevant versions (hataori, Claude CLI, OS, model/effort), labelled
fixtures, expected versus actual observation, evidence location and disposition.
“Pending” is a blank placeholder, not an observed result. Add the operator,
times/deadline and exact unresolved gate to each row or its linked private run
record. PASS requires every assertion; observed violations are FAIL; a gate,
unexecuted action or missing required evidence is NOT RUN. Do not turn a partly
observed case into PASS.

| Case | Tested commit / versions | Fixtures | Expected | Actual | Evidence location | Result |
| --- | --- | --- | --- | --- | --- | --- |
| S0 gates | Pending | ROOT | All prerequisite merges/integration and authorizations verified | Pending | Pending | NOT RUN |
| S1 setup | Pending | ROOT, SCOPE, A, B, OWN, DIR | Owned isolated fixture; existing thread states and identities recorded | Pending | Pending | NOT RUN |
| G1 guest/unlinked | Pending | GUEST, A, DIR | Daemon refusal; no post/input/turn/start/file change | Pending | Pending | NOT RUN |
| S2 independence | Pending | PERSON, A/CA/SA, B/CB/SB | Separate correct answers and local follow-ups | Pending | Pending | NOT RUN |
| S3 shared decision | Pending | A, B, DIR | Durable A note; B reads and recalls value without being told it | Pending | Pending | NOT RUN |
| S4A worker return | Pending | CA, WA/SWA/HA | Accepted start and home CA; WA completion reported in A only | Pending | Pending | NOT RUN |
| S4B worker return | Pending | CB, WB/SWB/HB | Accepted start and home CB; WB completion reported in B only | Pending | Pending | NOT RUN |
| G2 guest/linked | Pending | GUEST, B, DIR | Daemon refusal; no input/turn/start/file change | Pending | Pending | NOT RUN |
| S5 sleep/close | Pending | A, B, CA, CB | Daemon sleep/close; original service names/states preserved | Pending | Pending | NOT RUN |
| S6 stop/scrub | Pending | ROOT, owned sessions, RAW, PUBLIC | Only owned activity stopped; retained evidence scrubbed/reviewed | Pending | Pending | NOT RUN |

## S6 — Fixture-scoped stop, retention and scrubbing

On an unexpected start, file change, identity mismatch or deadline, stop sending
probes and approving proposals. Retain events, refusals, delivered posts and
before/after files before any repair. Stop only recorded fixture threads after
checking their current identity and turn; no broad process matching or unrelated
PID termination. Existing forms for this future authorized fixture are:

```sh
hataori thread --root "$acceptance_root" "$owned_thread_number"
hataori stop --root "$acceptance_root" "$owned_thread_number"
hataori close --root "$acceptance_root" "$owned_thread_number"
```

Use `stop` only for the owned active turn; serialize it with fixture inputs.
Wait for turn end, resolve only owned open questions/proposals through existing
controls, then close idle/asleep workers and conversations. Complete S5's
asynchronous-transition observations and preserve external-thread state history before daemon shutdown
or manual service cleanup. Finally close OWN and stop only the fixture foreground daemon with SIGINT/SIGTERM. Daemon shutdown
alone leaves agent sessions running; verify owned sessions are closed first.
If close refuses, record the hold and keep the owned fixture for its operator;
do not delete directories or kill an unknown process to bypass it.

Retain ROOT, workspaces (including any unexpected edits) and RAW privately until
the operator verifies no work remains and authorizes any later deletion.
This procedure performs no workspace reset/removal. After evidence review, the
operator may retire only the disposable bot/threads under the separate fixture
authorization. Do not archive/delete A/B before recording lifecycle results.

Scrub credentials, tokens, login material, hostnames, local absolute paths,
private user/channel/thread/session IDs and unrelated repository/chat content.
Keep the alias map private, use consistent aliases in PUBLIC, and preserve
ordering, event positions, outcome, relative note names and digest comparisons.
Review both text and image metadata. Never publish raw state databases, MCP
configuration, session directories or provider transcripts. A reviewer checks
scrubbed excerpts against RAW and the tested commit, plus repository links and
all existing flags against merged main. Record limitations and missing evidence
explicitly. This document changes no design decision or parent completion gate.
