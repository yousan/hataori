# Codex Discord selection and conversation lifecycle acceptance procedure

Preparation for [#1313](https://github.com/yousan/hataori/issues/1313), delivered
by [#2360](https://github.com/yousan/hataori/issues/2360). No live experiment
was run for this document. All live results are **NOT RUN**. This procedure
neither completes #1313/#316 nor releases their external-environment hold.

## Source baseline and scope

Commands, configuration keys, selectors and source links were checked against
merged main **`349680dd770708146cb11cf1c97c9df968a1a44d`**. Repository-relative
links below refer to this checkout; reproduce the audit at that named commit.
The #317–#325 foundations are merged. This preparation needs no open PR or
live environment. Before execution, recheck parent criteria, ownership, open
PR paths and the tested commit; update the procedure if its contracts differ.
Do not import unmerged implementation or repeat the merged adapter checks.

| Contract | Merged source / existing test |
| --- | --- |
| Installed CLI and unchanged login; adapter boundary | [Overview 3.4](../design/overview.md#34-decision), [5.3](../design/overview.md#53-agent-adapter), [Appendix E Codex](../design/overview.md#codex) |
| Discord intents and channel permissions | [Requirements](../../README.md#requirements), [Discord driver](../../internal/surface/discord/driver.go) |
| Agent selection, scope defaults and order precedence | [Configuration](../configuration.md), [config parser](../../internal/instance/config.go), [TestAgentConfigSelectionAndDefaults](../../internal/instance/agent_config_test.go), [TestAgentAndItsDefaultsFromTheTriggerLineOrTheScope](../../internal/chat/model_test.go) |
| Launch, environment filtering and command-line trust override | [Codex adapter](../../internal/agent/codex/adapter.go), [TestCodexStartsAndAnswers](../../cmd/hataori/e2e_codex_test.go) |
| Follow-up and native conversation resume | [Codex codec](../../internal/agent/codex/codec.go), [TestCodexFollowUpContinuesTheSameThread / TestCodexIdlePeriodSleepsAndTheNextPostResumes](../../cmd/hataori/e2e_codex_criteria_test.go) |
| Idle eligibility, process stop and resumed session | [Runner](../../internal/runner/runner.go), [TestAThreadKeepsItsAgentAcrossSleepRestartAndAConfigChange](../../cmd/hataori/e2e_restart_test.go) |
| Question and typed chat answer | [Codex requests](../../internal/agent/codex/requests.go), [TestCodexQuestionsAndApprovalsInTheThread](../../cmd/hataori/e2e_codex_test.go), [chat follow-up](../../internal/chat/frontend.go) |
| CLI syntax and observable fields | [Command usage](../../cmd/hataori/main.go), [ThreadInfo](../../internal/control/control.go), [event schemas](../../internal/control/events.go) |
| Private fixture correlation and process files | [Store path](../../internal/store/store.go), [schema](../../internal/store/migrations.go), [host file names](../../internal/host/spec.go) |
| Existing live-provider check and its limits | [TestRealCodex](../../cmd/hataori/real_codex_test.go), [testing guidance](../testing.md#codex) |
| Docs filters and retained merge gates | [CI filters](../../.github/filters.yml), [CI workflow](../../.github/workflows/ci.yml), [merge gate](../testing.md#the-merge-gate) |

This deliverable changes only this document. It does not implement runtime,
tests, configuration, protocol or shared design. Capture replay uses a fake
chat surface and captured app-server output. The standalone `TestRealCodex`
uses a real CLI with a **fake chat surface**, is Linux-only at this baseline,
and is also **not a real Discord result**. Its `start`, `follow-up`, `question`
and `sleep and wake` steps are supporting references, not substituted evidence.
Do not rerun it for this preparation. Interrupt, daemon crash, approvals and
30-minute turns remain with their existing gates; this child adds none.

## Authorization and disposable boundary

Actual execution waits for #1313's owner to supply an authorized isolated
Discord bot/server/channels, a harmless disposable repository, and a real
Codex included-usage environment. This document grants no account access,
spending, login/provider change, deployment or service permission. Preserve
the parent's independent implementation review, separate authority/privacy
review, applicable Claude review, protocol version/goldens, and final-head /
actual-main gates. A documentation review cannot satisfy live acceptance.

Use a dedicated OS user or disposable machine and a new private instance
root, with no production data/configuration, unrelated agent processes or
shared workspaces. The operator supplies the approved existing CLI login in
that boundary; never copy credentials from another instance. Do not run login,
logout, install/update commands or edit the user's Codex configuration to make
this pass. If an approved login, model or question tool is unavailable, retain
the exact limitation and mark that assertion NOT RUN. Unexpected login prompts
end the run; `login_relay: false` prevents an automatic login command.

Only the operator's own fixture root, daemon, sessions and Discord threads may
be started, inspected or stopped. No production restart, global process kill,
workspace reset/removal, recursive deletion or configuration replacement is
part of this procedure. Retain evidence and work when ownership is uncertain.

## Setup and configuration integrity

1. Record the tested Git commit, build identity and modified flag, platform / OS
   version / architecture, installed CLI version, selected model/effort and the
   operator's authorization references. `hataori` below means that tested binary;
   `codex` means the exact installed executable configured for the fixture.
   Version probes are the existing read-only forms:

   ```sh
   hataori version
   codex --version
   ```

   Bind the binary to its source SHA independently of its displayed version;
   an unknown build provenance leaves the build assertion NOT RUN. Do not
   infer the installed CLI version from the repository's capture directory.
2. Prepare an owner-only evidence directory outside the instance root. Keep
   raw observations private. Use stable aliases `ROOT_A`, `CHANNEL_SCOPE`,
   `CHANNEL_ORDER`, `THREAD_SCOPE`, `THREAD_ORDER`, `WORKSPACE_A`, `SESSION_A`,
   `PROCESS_A` and `CONVERSATION_A`. Preserve equality/difference across captures,
   event positions, times and counts. Publish no host names, absolute local
   paths, service/user/native conversation IDs, tokens, login files, raw
   database, environment dump or full launch specifications. Review every
   sanitized excerpt before publication; use only nonsecret fixture prompts.
3. With the operator, identify the effective Codex home (`CODEX_HOME` when
   already set in the daemon's environment; otherwise that user's `.codex`)
   and any user configuration files it includes. Do not set or repurpose
   `HOME`/`CODEX_HOME`. Before startup and after cleanup, record existence,
   SHA-256, modification time and permissions of `config.toml` and the agreed
   additional **configuration-only** files, with an operator-approved local
   inspection tool. Compare locally and publish only aliases and equality
   results, never contents. Missing-before must remain missing-after. A read
   error is unknown, never equivalent to absence. Do not read/copy credentials
   to establish this comparison. Record the inventory's limits explicitly;
   a checksum of `config.toml` alone cannot prove every configuration file was
   unchanged. Rollouts and caches written by normal CLI use are distinct from
   user configuration. Do not erase them or restore settings to hide a change.
4. The operator prepares regular, owner-only `config/hataori.json` and the
   disposable bot's token file under the fresh root. Use the following template
   with every placeholder replaced locally; retain a sanitized config reference.
   The default/scope B selects `claude-code` solely to make the explicit Codex
   override observable. No order without `agent:codex` is sent to scope B and
   no Claude turn is authorized. Both adapters are registered names in the
   tested binary. Do not enable supervisors, plugins, remote workers, terminal
   attachments or other scopes for this run.

   ```json
   {
     "owner": "observer",
     "people": [
       {"name": "observer", "ids": ["discord:<fixture-observer-id>"]}
     ],
     "trigger": "!accept",
     "idle": "90s",
     "login_relay": false,
     "agent": "claude-code",
     "scopes": [
       {"key": "<scope-channel-id>", "client": "discord", "enabled": true, "agent": "codex"},
       {"key": "<order-channel-id>", "client": "discord", "enabled": true, "agent": "claude-code"}
     ],
     "drivers": {
       "discord": {"bot_id": "<fixture-bot-id>", "token_file": "discord-token"}
     },
     "adapters": {
       "claude-code": {},
       "codex": {
         "command": "<operator-verified-codex-executable>",
         "model": "<approved-available-model>",
         "effort": "low",
         "sandbox": "read-only",
         "approval_policy": "never"
       }
     }
   }
   ```

   `token_file` is a plain file name relative to `config/`; no token belongs
   in this document or public evidence. `idle` must be positive and long
   enough to observe a turn before sleep. Use a clean fixture repository
   without project instructions, `.codex/` configuration, hooks or MCP servers.
   The adapter's launch trust override prevents a workspace trust write to
   user `config.toml`; it does not stop Codex from loading project settings.
   The configured sandbox is not evidence of isolation by itself.
5. Before starting, verify the operator-supplied bot already meets the
   [Discord requirements](../../README.md#requirements): Message Content
   privileged intent enabled and, in **both** fixture channels, View Channel,
   Read Message History, Create Public Threads, Send Messages in Threads,
   Attach Files, and Add Reactions (for lamps, as the driver documents).
   A gateway connection alone does not prove these permissions. Missing
   prerequisites leave the affected cases NOT RUN; this procedure does not
   authorize changing an existing application or server's permissions.
   In its own foreground terminal start only the fixture daemon:

   ```sh
   hataori run --root "$fixture_root"
   ```

   `$fixture_root` is the operator-verified disposable root, not an inferred
   default. Record the daemon's PID and process start identity for cleanup.
   Wait for the fixture bot's actual Discord connection before sending an
   order. Read the fixture with these existing CLI forms in another terminal:

   ```sh
   hataori threads --root "$fixture_root"
   hataori thread --root "$fixture_root" "$thread_number"
   hataori events --root "$fixture_root"
   ```

   `$thread_number` comes from the verified new thread, never from a Discord
   ID or a hataori session number. Save successive private event snapshots
   and chat observations under new evidence names, without overwriting them.

## Identity and evidence correlation

A hataori **thread number**, its **workspace**, its persisted **session row**,
the currently running **app-server process**, and the native **Codex
conversation ID** are different identities. Discord channel/thread IDs are
links to the hataori thread. ThreadInfo exposes `agent`, `state`, `links` and
turn summaries, but neither the native conversation ID nor the session row
number or app-server PID. Its empty `terminal` is normal for Codex on pipes.
A remembered word alone cannot establish native conversation continuity: a
replacement session can receive earlier thread context.

On the disposable database **only**, an operator with SQLite CLI may take
this read-only correlation snapshot before/after follow-up and sleep/wake:

```sh
sqlite3 -readonly "$fixture_root/state/hataori.db" '
SELECT t.id AS hataori_thread, t.workspace,
       l.client, l.channel, l.thread AS chat_thread,
       s.id AS hataori_session, s.agent, s.agent_session_id, s.state
FROM threads t JOIN sessions s ON s.thread_id = t.id
LEFT JOIN links l ON l.thread_id = t.id
ORDER BY t.id, s.id, l.id;'
```

The query uses the baseline schema; retain all rows for the two fixture
threads so a replacement cannot be hidden by selecting only the latest row.
Alias its identifiers before publication. This is private test observation,
not a new supported database API. A missing SQLite tool or unavailable native
ID leaves continuity NOT RUN; do not export the database or assume success.

`state/sessions/<session>/command.pid` identifies the recorded agent PID;
`host.pid` identifies its session host. The directory uses the **session row**,
not the thread number. Record the actual process executable, PID and OS start
identity privately using the operator's platform inspection method, correlating
it with the fixture launch. A PID file alone can be stale or reused. After
sleep prove the original app-server process has exited, then observe a new
launch on wake; PID inequality alone is insufficient. No particular numeric
PID is required to survive or change. There is no CLI process-identity or
native-conversation command at this baseline. If the platform cannot establish
process ownership/exit, mark that assertion NOT RUN and retain the limitation.

For each stage correlate CLI/event positions (`input`, `turn_started`,
`turn_ended`, `text` and `request` when present), session/turn numbers and real
Discord delivery. Count one final answer per intended completed turn in the
same Discord thread, with no duplicate answer or second thread. Separate
order echoes, question posts, progress/commentary, status lamps and completion
pings from final answers. An event says what hataori recorded; it does not
prove a Discord message arrived. Retain actual chat message aliases/times and
scrubbed final-answer event excerpts. Predeclare a window after each turn for
outbox delivery and duplicates, and a longer window covering `idle` plus process
shutdown for sleep. Record exact windows; timeout or unexpected duplication
fails an attempted case, while an absent prerequisite is NOT RUN.

## Live sequence (run for both selection paths)

1. **Scope selection and start.** In `CHANNEL_SCOPE`, the authorized observer
   posts an order with no `agent:` option:

   ```text
   !accept repo:<approved-disposable-repository-url> Remember the word marigold for this conversation. Reply only: scope-start
   ```

   Expected: one new Discord thread linked to one hataori thread/workspace,
   current session `agent: codex`, a nonempty native conversation ID, one
   completed caller turn and exactly one final `scope-start` answer in that
   Discord thread. Record the configured adapter model/effort and the CLI's
   displayed values separately. ThreadInfo can retain the requested values
   until the agent reports them; label that fallback instead of calling it
   independent proof of the actual model/effort. The agent's prose identifying
   itself is insufficient.
   Source: selection/config tests in the source table and
   `TestCodexStartsAndAnswers`; supporting live step `TestRealCodex/start`.
2. **Order selection and start.** In `CHANNEL_ORDER` (whose configured agent is
   `claude-code`), post:

   ```text
   !accept repo:<approved-disposable-repository-url> agent:codex Remember the word cornflower for this conversation. Reply only: order-start
   ```

   Expected: a distinct new fixture thread/workspace, with Codex selected by
   this order over the scope/default, one completed turn and exactly one final
   `order-start` answer in its own Discord thread. Observe no Claude session
   row or launch for that order. This intentional second thread is not a wake
   or duplicate. Source: `TestAgentAndItsDefaultsFromTheTriggerLineOrTheScope`
   and `TestAgentConfigSelectionAndDefaults`, plus Codex start evidence above.
3. **Follow-up.** Before the configured idle deadline, send in each resulting
   Discord thread: `What word did I ask you to remember? Reply only that word.`
   Expected: `marigold` / `cornflower` once in the corresponding thread, one
   new completed turn per input, same hataori thread, workspace, session row
   and nonempty native conversation ID. Observe the live process; if it slept
   before this input, record that and repeat the awake-follow-up case with an
   adequate fixture idle interval in a new run. Source:
   `TestCodexFollowUpContinuesTheSameThread`, codec `turn/start`, and
   `TestRealCodex/follow-up`.
4. **Sleep.** After the follow-up finishes, send nothing, attach no terminal
   and leave no open question/background task. Wait across the declared idle
   window. Expected: each fixture thread reports `state: asleep` and its
   original app-server process has exited. The workspace, persisted session
   row and native conversation ID remain recorded. Capture the asleep state
   **before** posting a wake message. No extra reply or thread appears merely
   because it slept. Source: runner idle/sleep handling and
   `TestCodexIdlePeriodSleepsAndTheNextPostResumes`.
5. **Wake.** In each original Discord thread send the same recall question.
   Expected: a new app-server launch resumes the same native conversation,
   with the same hataori thread, workspace and session row; the remembered
   word is posted once and the new turn completes once. Compare all identity
   snapshots, process observations and chat records. Codec `thread/resume`
   uses the saved ResumeID; capture replay asserts one `thread/start` and one
   matching `thread/resume`. This does not mean outgoing protocol bytes are
   exposed by the live CLI. Do not claim such a wire capture without actual
   instrumentation. A new session/native ID, even with successful recall,
   fails continuity. Source: codec/runner resume, the idle Codex test above
   and `TestRealCodex/sleep and wake`.
6. **Question answered in chat.** While each thread is awake, ask:
   `Use request_user_input_async to ask which colour I like, then wait for my answer and reply with it. Do nothing else.`
   Expected: an actual non-approval `request` with question text, rendered in
   that same Discord thread. A prose question without a recorded tool request
   does not satisfy this case. Record its request/session alias and available
   choices; answer with the next **typed Discord message** `blue`, without
   starting another order or answering from the CLI. Expected: the agent
   receives the answer and produces one final answer containing `blue` in the
   same thread, with the same session/native conversation and no duplicate
   delivery. Compare request and answer event/chat positions. Source:
   `TestCodexQuestionsAndApprovalsInTheThread` (`question_async`,
   `question_after_turn`, `question_plan`), codec request/answer handling, chat
   follow-up, and `TestRealCodex/question`.

   Async requests need not block or end the requesting turn: the answer may
   steer an active turn or start a following turn. Record the actual turn
   boundaries and count each intended final answer once; do not demand one
   fixed number of turns for both forms. Distinguish the question display
   from its answered final response. This tests a question, not an approval
   dialog. If the installed CLI never offers the tool, record NOT RUN with
   its exact version and behavior; do not invent a request or change login,
   provider or user configuration to force it.

## Stop, cleanup and integrity comparison

Finish observations and retain any failure evidence first. For each verified
fixture thread with an active turn, the owner may interrupt it using:

```sh
hataori stop --root "$fixture_root" "$thread_number"
```

Once eligible, close each fixture thread, retaining its workspace:

```sh
hataori close --root "$fixture_root" "$thread_number"
```

An open question, running turn or holding background task may refuse close;
record it and resolve only this fixture through its approved owner flow. Do
not broaden teardown to unrelated sessions. Close all owned sessions before
stopping the fixture daemon by SIGINT/SIGTERM in its own foreground terminal;
daemon shutdown alone can leave session hosts/agents running. Account for the
start identity and exit of every process this run started, without signaling
a reused PID. Unknown ownership requires retaining the fixture for the owner.
Do not use `remove`, delete/reset the workspace or erase provider rollouts.

Take the after-run user-configuration measurements from setup and compare
existence, content hashes, modification times and permissions for every agreed
file. Report FAIL on a change, NOT RUN on missing observations, and do not
restore/overwrite user files to make the comparison pass. Report any login or
account intervention separately; it invalidates this run's unchanged-login
claim. Preserve the fixture root, workspaces and private evidence for owner
retention review. External bot/token disposal is a separate owner action.

## Blank evidence record

Copy for each live run. Leave unknown values blank and statuses NOT RUN;
PASS requires observations from this run, FAIL requires the mismatch and its
evidence. Preparation checks and earlier fake/live-provider tests cannot fill
these rows. No live result is prefilled as passed.

| Run identity | Value |
| --- | --- |
| Date/time / observer / cleanup-owner aliases | |
| Named source baseline / tested commit / build version / modified flag | |
| Platform / OS version / architecture / installed Codex CLI version | |
| Adapter executable alias / model / effort / sandbox / approval policy | |
| Parent authorization references: isolated Discord and included usage | |
| Root / repository / bot / channel / observer fixture aliases | |
| Sanitized config reference / idle / observation windows | |
| Effective Codex-home alias / config inventory and limits | |
| Before/after existence, SHA-256, modification time and permissions | |
| Login unchanged observation / any interventions | |
| Private raw evidence / sanitized evidence / scrub-review references | |
| Remaining parent holds and required reviews | |

Copy these identity rows for **each** selection path and stage:

| Stage / action / time | Hataori thread | Discord thread | Workspace | Session row / agent | Process identity / alive or exited | Native conversation | Event positions / sanitized evidence location |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Scope start | | | | | | | |
| Order start | | | | | | | |
| Follow-up | | | | | | | |
| Asleep before wake | | | | | | | |
| Wake | | | | | | | |
| Question / typed answer | | | | | | | |
| Closed / cleanup | | | | | | | |

| Case / selection path | Action | Expected result | Actual result | PASS / FAIL / NOT RUN | Sanitized evidence location / time / positions |
| --- | --- | --- | --- | --- | --- |
| Scope selection/start | Order without agent option | Codex session, one thread/workspace and one start answer | | NOT RUN | |
| Order selection/start | Explicit agent:codex over other scope default | Codex selected, no Claude launch, one start answer | | NOT RUN | |
| Awake follow-up (copy per path) | Recall word | Same thread/workspace/session/native ID; one answer and completed turn | | NOT RUN | |
| Sleep (copy per path) | Wait past idle | Asleep observed, original process exited, conversation retained | | NOT RUN | |
| Wake (copy per path) | Recall in same thread | New launch, same session/native ID/workspace, one recalled answer | | NOT RUN | |
| Question (copy per path) | Tool request then typed blue | Rendered non-approval question, matched answer and one final response | | NOT RUN | |
| Delivery (each intended turn) | Count actual Discord replies | Exactly one final answer, no duplicate or extra thread | | NOT RUN | |
| Configuration/login integrity | Compare before/after measurements | Agreed user config unchanged; no login intervention | | NOT RUN | |
| Cleanup | Stop/close owned fixtures and daemon | Owned processes accounted for; workspace/evidence retained | | NOT RUN | |

Overall live verdict: **NOT RUN**. Missing observability / unresolved holds:
______. Evidence reviewer / date: ______. Parent acceptance status: ______.

## Offline documentation checks

Review all commands, keys, SQL fields, selectors and links against the named
merged baseline. Check Markdown and relative-link targets/heading fragments;
record tools and outcomes on the PR separately from the blank live record.
Run `gofmt -l .` (empty output) and `GOMAXPROCS=4 go vet ./...`. No Go package
is touched, so no local runtime package tests are required for this document;
tmux tests remain CI-only. The existing fake/capture selectors in the source
table are references, not instructions to use real services during preparation.

Apply docs-only CI filtering honestly: Linux/macOS jobs skipped under the
repository filters are **skipped**, not executed suites or live Discord PASS.
The landing owner retains the merge-result and actual-main gates; this PR
performs no live service/provider/device operation and does not merge itself.
