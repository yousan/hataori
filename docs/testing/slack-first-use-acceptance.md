# Real Slack first-use acceptance procedure

Preparation for [#1303](https://github.com/yousan/hataori/issues/1303), delivered
by [#2380](https://github.com/yousan/hataori/issues/2380). **No live run was
performed. Every live result starts as NOT RUN.** This document does not
complete #1303 or the [Slack phase #337](https://github.com/yousan/hataori/issues/337).
Restart, recovery, catch-up and blocked-sink ACK experiments remain in
[#1304](https://github.com/yousan/hataori/issues/1304).

## Source baseline and evidence boundary

The documentation and source audit used merged main
`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`. Recheck these links and the tested
implementation before execution; a later merge does not automatically validate
this procedure. No open implementation branch is needed to prepare it.

| Source | Established contract or current limitation |
| --- | --- |
| [Overview 5.2](../design/overview.md#52-chat-front-end-and-surface-driver), [8](../design/overview.md#after-phase-1), [Appendix E Slack](../design/overview.md#slack) | Shared authorization and conversation model; planned Slack acceptance. Appendix E explicitly leaves the Socket Mode three-second deadline unverified. |
| [Recorded maintainer decision](https://github.com/yousan/hataori/issues/337#issuecomment-6999844275) | Another app's incoming webhook becomes a `Webhook` author, allowed when its captured ID is registered under a person as `slack:<id>`. Other apps' bots are dropped; all own-app posts, including its webhook, are dropped. Text commands follow the trigger word; no custom slash commands are required. |
| [Settings decoder](../../internal/surface/slack/config.go) | Offline validation of `bot_token_file`, `app_token_file`, `team_id`, `bot_id`; token files must be plain names. It neither loads tokens nor authenticates identities. |
| [Author helper](../../internal/surface/slack/inbound_author.go), [address helper](../../internal/surface/slack/inbound_address.go) | Consume already verified, normalized facts; they do not establish how a real Slack payload proves webhook authorship or thread identity. |
| [ACK helper](../../internal/surface/slack/ack_dispatch.go), [choice helper](../../internal/surface/slack/choice_dispatch.go), [question handling](../../internal/chat/questions.go) | ACK precedes queued work in the helper; no service deadline is implemented there. Choice dispatch consumes normalized input. The front end resolves its button token to a pending request/option and passes that option's agent-facing value as the answer. |
| [Thread planner](../../internal/surface/slack/thread_open_plan.go), [chat front end](../../internal/chat/frontend.go) | Normalized root reuse and shared input handling are reference points, not live Slack integration evidence. |
| [Binary registration and command usage](../../cmd/hataori/main.go), [configuration](../configuration.md), [dependencies](../../go.mod) | At this baseline Slack is not registered in the binary, `slack-go/slack` is not a dependency, and shared configuration docs have no runnable Slack setup. |
| [Capture inventory #341](https://github.com/yousan/hataori/issues/341) | Real envelopes, manifest/scopes, provenance, request/response and timing evidence remain an execution gate. There is no committed `internal/surface/slack/testdata/` inventory at this baseline. |

These are source observations and recorded decisions, not an assertion that the
current binary can run Slack. Do not synthesize an envelope or fill a missing
capture from memory. Offline helper tests, local fake-service acceptance and a
real agent behind a fake surface cannot substitute for this real Slack run.

## Execution gates and disposable fixtures

Writing/reviewing this document requires none of the gates below. Executing it
requires all of them, supplied and recorded by #1303's authorized owner:

| Gate | Required evidence before execution |
| --- | --- |
| [#341](https://github.com/yousan/hataori/issues/341) | Merged, reviewed real captures and manifest/scopes inventory, including other-app and own-app webhooks, other bots, human replies and `block_actions`; unresolved capture questions remain explicit blockers. |
| [#342](https://github.com/yousan/hataori/issues/342) | Captured decoding, authenticated workspace/bot identity, Socket Mode, author mapping, deduplication and binary registration integrated; offline settings validation alone is insufficient. |
| [#343](https://github.com/yousan/hataori/issues/343) | Captured posting/reply integration available, with the settled Markdown and metadata policy. |
| [#344](https://github.com/yousan/hataori/issues/344) | Captured thread creation/root reuse and conversation integration available. |
| [#345](https://github.com/yousan/hataori/issues/345) | Captured buttons, ACK-before-choice delivery and text-command behavior integrated. |
| [#346](https://github.com/yousan/hataori/issues/346) | Required local-driver acceptance complete; fake/local results remain distinct from real-service evidence. |
| Isolated Slack environment | Operator-authorized disposable workspace/channel, an internal hataori app dedicated to this instance, a separate dispatcher app with an incoming webhook, a separate bot fixture and an authorized human. No production workspace or shared bot identity. |
| Real agent | Authorized included-usage Claude Code access, as #337's final real-service gate requires, with an approved installed version/model and existing login. No spending, provider/account changes, login transfer or credential copying is authorized here. |

Retain #1303/#337's independent/provider review, separate authority/privacy
review, applicable protocol version/goldens and final-head/actual-main gates.
The Codex-authored preparation also awaits the parent's required Claude review.
No setup, deployment, app installation or live access is authorized by this
blank procedure. Missing gates keep the affected cases NOT RUN.

Use a fresh private instance and disposable repository under an operator-owned
fixture boundary. Keep raw evidence outside its working directory. Register
stable aliases in a private fixture inventory, preserving equality across all
observations:

| Alias | Meaning and identity proof |
| --- | --- |
| `INSTANCE_A`, `REPO_A` | Disposable instance/build and harmless repository; no production data/config. |
| `TEAM_A`, `CHANNEL_A` | Authorized isolated workspace and enabled channel. |
| `APP_H`, `BOT_H` | Hataori's app and authenticated bot; matched to the tested instance. |
| `APP_D`, `WEBHOOK_D`, `PERSON_D` | Separate dispatcher app, captured opaque webhook author ID, and person whose `ids` includes `slack:<captured-author-id>`. The private inventory proves `APP_D` differs from `APP_H`. |
| `APP_B`, `BOT_B` | Another app's bot, separate from the incoming-webhook fixture. |
| `PERSON_H`, `USER_H` | Authorized human and captured Slack user identity registered under that person. |
| `ORDER_A`, `ROOT_A`, `FOLLOWUP_A` | Order message, canonical Slack root message, and follow-up; retain exact equality/order privately. |
| `THREAD_A`, `WORKSPACE_A`, `SESSION_A`, `AGENT_CONVERSATION_A` | Hataori thread, disposable working directory, session and native agent conversation correlated with `CHANNEL_A`/`ROOT_A`. |
| `QUESTION_T`, `QUESTION_B`, `ANSWER_T`, `ANSWER_B` | Two distinct real-agent questions and their text/button answers. |

Capture identity evidence first: for each real input retain the observed
`subtype`, `bot_id`, `app_id`, `user` and their **absence** where absent, plus
workspace/channel/message/root binding and the capture-backed decoder's author
kind/opaque ID. Explain from #341's observations how a webhook is distinguished
from a bot and a human. Do not assume the display name, message text or presence
of `bot_id` alone establishes that distinction. Do not guess whether `BOT_H`
is present on an own-app webhook. Compare app and bot identities independently.
Unknown or contradictory provenance blocks execution; never register an
invented author ID to make a case pass.

## Setup record: pending integration is explicit

1. Record tested commit/build provenance, OS/architecture, hataori version,
   actual installed Claude Code version/model, actual Slack library version,
   app manifest revision and capture revision. Preserve authorization references
   privately. Design's `slack-go/slack` v0.36.0 is a selected baseline, not proof
   of the version used by a future build.
2. **PENDING:** after the driver merges, the owner records a reviewed runnable
   Slack configuration and startup/stop command from that merged main. This
   document supplies no speculative startup command or copyable full config.
   The four settings above are an offline schema only; actual token loading,
   `auth.test`, scope enablement and people mapping must be verified separately.
   Token contents and webhook URLs never belong in configuration evidence.
3. **PENDING:** select the merged capture/instrumentation mechanism that records
   envelope-read time, matching ACK completion and sink/agent receipt without
   secrets. No live ACK timing command or Slack capture script is claimed here.
   If this cannot be observed, the affected assertion stays NOT RUN.
4. Once those gates are met, use only the disposable instance. Record a baseline
   with no thread/session/workspace for `ORDER_A`, no pending questions, and the
   identities/authorization above. Disable unrelated scopes, supervisors and
   plugins in the fixture. The operator records the exact trigger/repository
   syntax verified against the tested merged configuration; no unmerged flag or
   custom slash command is required.
5. The existing read-only CLI forms below are verified against the baseline
   command usage. Run them only against the future authorized fixture; they
   cannot make the baseline binary support Slack. Replace angle placeholders
   locally, and sanitize all output before publication.

   ```sh
   hataori version
   hataori threads --root <fixture-root>
   hataori thread --root <fixture-root> <thread-number>
   hataori events --root <fixture-root> --after <recorded-position>
   ```

Private fixture root values must be explicit for every instance command. A
missing login, unsupported CLI question flow or unexpected credential prompt
stops the run; do not change account/login settings to force success.

## Cases: actions, exact observations and evidence

Run positive cases sequentially with harmless, unique prompt markers. A real
agent must acknowledge each marker in its response so receipt can be correlated;
a posted message alone does not prove agent receipt. Preserve the thread,
session and native agent conversation identifiers, counts and event positions
before and after every step. An identity change or extra invocation fails that
assertion; an unavailable observation leaves it NOT RUN.

| Case / parent mapping | Action and before observation | Expected after observation | Required evidence |
| --- | --- | --- | --- |
| S1: #1303 webhook order | From `APP_D`'s authorized incoming webhook, post one valid trigger order with `repo` and a harmless start marker into enabled `CHANNEL_A`. Before: zero correlated threads, sessions and workspaces; `WEBHOOK_D` is mapped to `PERSON_D`. | Exactly one root conversation, `THREAD_A`, `WORKSPACE_A`, `SESSION_A` and `AGENT_CONVERSATION_A`. Slack replies are under the order's canonical `ROOT_A`; the real agent acknowledges the start marker. No second thread/session is created by hataori's replies. | Scrubbed real incoming event and author mapping, root/channel/message binding, before/after thread/session/workspace counts, agent input/output and first Slack reply references. Webhook HTTP success alone is insufficient: its response does not supply the root message identity. |
| S2: #1303 follow-up | After S1 completes, send one new marker through the same allowed `WEBHOOK_D` into `ROOT_A`'s thread using the verified thread binding. Before: one existing thread/session/conversation; record their identities and event position. | One new input and corresponding agent reply in that conversation. `THREAD_A`, `WORKSPACE_A`, `SESSION_A`, `AGENT_CONVERSATION_A` and root binding remain equal; correlated thread/session counts remain one. | Captured follow-up envelope with root binding/author, input receipt and response marker, before/after identity comparison and count deltas. A new agent process alone is not proof of a new conversation; inspect the session/native identity. |
| S3: #1303 text answer | Ask the same real agent for one harmless question `QUESTION_T` using the tested CLI's supported question mechanism. Before answering: record its pending question and waiting state in `THREAD_A`. `PERSON_H` posts unique text `ANSWER_T` in that thread. | Exactly that pending question is answered once; the real agent receives `ANSWER_T`, resumes and acknowledges it in the same session/conversation. No new thread/session; no pending copy of `QUESTION_T`. | Agent question and waiting observation, Slack question/text answer, captured human identity, answer dispatch/agent receipt, resumed response and before/after identities. If prompting fails to produce a real pending question, this case is NOT RUN, not PASS. |
| S4: #1303 button answer and observed ACK | Obtain a distinct real pending question `QUESTION_B` with choices in the same conversation. Before: record waiting state, question/message binding and choice token privately. `PERSON_H` presses one button once. | Matching envelope ACK completes before sink work; the selected button token resolves to the matching pending question/option once, and the agent receives and acknowledges that option's agent-facing answer value. No Slack interaction error, extra answer or new thread/session. | Real `block_actions`, message/choice/author binding, ACK timings below, button-token equality from posted choice through received press and sink dispatch, then request/option resolution and the corresponding agent-facing value's receipt. Record pending-before/resumed-after observations. These two token representations need not be equal; redact each with a consistent alias and preserve their mapping. UI success alone does not prove delivery. |
| P1: #337 own-app webhook policy retained for #1303 | With baseline counts recorded, post a harmless trigger through `APP_H`'s own incoming webhook. | No new thread/session/workspace or agent input; classified as own-app and dropped, regardless of people mappings. | Captured own-app provenance and authenticated identity comparison, filtered observation and zero count/input deltas over the bounded observation window. |
| P2: #337 own-bot policy | Observe the real own-bot posts from S1–S4; record counts immediately before each. | Each is dropped as own input; no recursive agent invocation or new thread/session. | Actual own-post envelope(s), own app/bot identity comparison and zero extra input/count deltas. |
| P3: #337 other-bot policy | Post one harmless trigger with `BOT_B`, distinct from `WEBHOOK_D`, after recording baseline counts. | Classified as another app's `Bot` and dropped; zero new thread/session/workspace or agent input. | Captured bot provenance, classification and zero count/input deltas. Do not relabel bot output as a webhook. |

For P1–P3, define and record the observation window before sending: it must
include receipt and classification of the corresponding event and a subsequent
settled fixture snapshot. Mere silence during an arbitrary sleep is insufficient.
If receipt/classification cannot be established, retain NOT RUN. A wrong
classification or any forbidden agent delivery is FAIL.

## ACK observations and limits

For each envelope in S1–S4/P1–P3, including those filtered as own/bot, record:

| Timing field | Meaning |
| --- | --- |
| Envelope alias and kind | Correlate the read and ACK using the observed `envelope_id`; publish only its stable alias. |
| `read_at`, `ack_completed_at` | Times from the same monotonic clock, or an explicitly documented measurement method/uncertainty. |
| `ack_elapsed_ms` | ACK completion minus envelope read, not agent response time. Missing completion is unknown/failure evidence, never zero. |
| `sink_started_at`, agent receipt | Demonstrate ACK-before-work independently of elapsed time; filtered inputs have no sink delivery. |
| Retry/error/UI observation | Preserve observed retry fields, write errors and any user-visible interaction error; do not infer delivery from ACK success. |

The acceptance target in [Appendix E](../design/overview.md#slack) is at most
**3,000 ms** per Socket Mode envelope while work continues. It is a **design
target whose service-deadline assumption remains unverified**. The overview's
source notes distinguish the documented HTTP interaction three-second deadline
from Socket Mode, whose cited documentation gives no deadline. Neither a fast
sample nor this procedure converts that assumption into a verified Slack fact.
Record each actual duration and sample count; any sample above the design target
fails that target. Unknown timing leaves its assertion NOT RUN. ACK-before-work
can fail even when elapsed time is small.

[#342](https://github.com/yousan/hataori/issues/342) and
[#345](https://github.com/yousan/hataori/issues/345) separately require a local
captured test to ACK within **1,000 ms** with a sink blocked for ten seconds.
Do not substitute those local limits/results for the real-service observations.
No delay injection, missing-ACK experiment, daemon kill, reconnect or recovery
step is part of this run; their existing owners remain #341/#1304.

## Blank evidence record

Copy this record per run; never overwrite a failed attempt. Populate every
column for every case, including a reason/evidence gap for NOT RUN. The versions
column includes OS/architecture, hataori build, Claude Code/model, Slack library,
manifest and capture revisions. Expected results refer to the exact case above.
Record ACK fields per observed envelope in an attached scrubbed timing table
linked from that case. No run metadata or actual result is filled by preparation.

| Case | Tested commit | Relevant versions | Labelled disposable fixtures | Expected | Actual | Evidence location | PASS / FAIL / NOT RUN |
| --- | --- | --- | --- | --- | --- | --- | --- |
| S1 | — | — | — | One thread/session; start received | — | — | NOT RUN |
| S2 | — | — | — | Same conversation; follow-up received | — | — | NOT RUN |
| S3 | — | — | — | Text answers real pending question once | — | — | NOT RUN |
| S4 | — | — | — | Button answers once; measured ACK before work and within design target | — | — | NOT RUN |
| P1 | — | — | — | Own-app webhook dropped | — | — | NOT RUN |
| P2 | — | — | — | Own-bot posts dropped | — | — | NOT RUN |
| P3 | — | — | — | Other bot dropped | — | — | NOT RUN |

PASS requires all observations and evidence for that case, including applicable
ACK fields. FAIL records an observed contradiction; NOT RUN records a missing
gate or observation. Never count a blocked/unobserved assertion as PASS.

## Fixture stop, cleanup and publication

Stop on an unexpected identity, scope, credential request, unauthorized input
or ambiguous ownership. Use the operator-recorded fixture stop command only
after matching the instance and its owned process identifiers. Interrupt/end
only this run's sessions, and stop only its own daemon/processes. Do not use a
global process match, production restart or recovery experiment for cleanup.

Retain raw evidence privately and retain any work whose ownership or contents
are uncertain. Remove only labelled disposable Slack messages/apps/fixtures
that the operator explicitly authorized for cleanup, after preserving evidence.
Do not reset/remove a working directory, erase credentials, log out, restore
configuration or delete an unrelated repository. Record cleanup results and
any retained fixture with its alias; leave destructive workspace disposal to
its existing safe operator procedure.

Before publication, scrub tokens, webhook URLs, authorization headers, signed
and private URLs, workspace names, service/person/native IDs, hostnames, local
absolute paths, e-mail addresses, repository secrets and unrelated message text.
Do not publish database/environment dumps or full launch specifications.
Use stable aliases that preserve app/bot/webhook distinctions, message/root
equality, timestamp ordering, counts, timing deltas and choice-token equality.
Inspect the sanitized artifacts manually; if scrubbing destroys necessary
proof, record the gap rather than manufacture replacement output.

A documentation reviewer checks relative paths/anchors and existing command
forms against the named merged baseline, the #337 decision, capture gaps,
all parent-to-case mappings, blank statuses and scope boundaries. Any future
execution report separately identifies its tested commit and evidence. A blank
record, documentation merge or successful CI is no claim of real Slack support
or parent/phase completion.
