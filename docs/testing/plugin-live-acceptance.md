# Real plugin restart, hooks and grants acceptance procedure

Preparation for [#1312](https://github.com/yousan/hataori/issues/1312), delivered
by [#2382](https://github.com/yousan/hataori/issues/2382). No live run was made
for this document. All live results are **NOT RUN**. A blank procedure does
not complete #1312, [#338](https://github.com/yousan/hataori/issues/338), or
any phase gate.

## Baseline, scope and execution holds

The documentation audit uses merged main
`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`. Relative links below refer to
this checkout; reproduce the source audit at that commit. Before execution,
recheck the tested commit, parent criteria, ownership and merged contracts.

| Established contract / supporting source | What remains unverified here |
| --- | --- |
| [Overview 7.3](../design/overview.md#73-plugins), [Appendix E Plugins](../design/overview.md#plugins), [plugin guide](../plugins.md) | Real-service restart recovery, hook outcomes and conversation filtering |
| [Python executable](../../examples/plugins/marker/marker), [manifest](../../examples/plugins/marker/hataori-plugin.json) | Installed Python, process restart, settings and records in the operator's fixture |
| [Example fake tests](../../cmd/hataori/e2e_example_plugin_test.go), [phase fake tests](../../cmd/hataori/e2e_plugin_phase_test.go) | Real Discord and real-agent observations; fake output is not live proof |
| [Plugin config](../configuration.md#plugins), [grant parser](../../internal/plugin/plugin.go), [runner](../../internal/plugin/run.go) | The fixture's effective grant and actual process identity |
| [Hook connection routing](../../internal/plugin/hook.go), [wire server](../../internal/wire/server.go) | Whether the observed run retained the primary request connection and complete hook/event coverage |
| [Protocol](../protocol.md), [event fields](../../internal/control/events.go), [CLI syntax](../../cmd/hataori/main.go) | Complete event positions and hook calls from the tested build |
| [Merge gate](../testing.md#the-merge-gate), [CI filters](../../.github/filters.yml) | Required final-head reviews and eventual actual-main acceptance |

This child adds only this document. It does not implement a plugin, alter a
manifest, token or grant, run services, change shared configuration/design,
or activate a phase. No sibling preparation issue is a prerequisite.

Actual execution remains a separate #1312 task, after **#337's final real
Slack phase gate** and the parent's merged foundations (#347–#354). Preserve
the [maintainer's recorded Slack-before-plugins decision](https://github.com/yousan/hataori/issues/337#issuecomment-7196133781)
and recheck the current parent holds before starting. The operator must
separately supply authorization, an isolated bot/server/channel and a real
Claude Code included-usage environment, as #338's final criterion specifies.
Preparing this file neither supplies those nor authorizes deployment,
account access, spending, login/provider changes or production work. Retain
independent/provider review, applicable Claude review, authority/privacy,
protocol/golden, final-head and actual-main gates.

The grant binds the plugin's **token-authenticated connection**. It is not
confinement against a hostile process running as the daemon's OS user: that
process can read state or change configuration, and an owner connection
without a token has owner authority. The process-group token-omission guard
catches mistakes; leaving the group can evade it. Another OS user is needed
for confinement (overview 7.3). The no-conversation case below proves only
what the daemon sends through the example's granted connections, not a
hostile same-user process boundary. No login-relay link/code belongs in any
plugin or evidence capture.

## Disposable setup, for later authorized execution

1. Allocate a dedicated OS user or disposable machine, a fresh private
   instance root, one harmless disposable repository, one Discord fixture
   channel and an authorized observer. Use separate fresh roots for runs
   `RECOVERY`, `HOOKS` and `NO_CONVERSATION`; never reuse their plugin state.
   Configure only the test-owned example plugin and one worker scope, without
   unrelated conversations or supervisors. Supply approved existing agent
   login through the operator's established isolated arrangement; do not copy
   credentials, install/update a CLI, change provider settings or run login
   commands. An unavailable environment leaves live rows NOT RUN.
2. Record source SHA, binary provenance/modified flag, OS/architecture,
   `hataori version`, `python3 --version`, `claude --version`, selected
   model/effort and protocol/manifest versions. Use the installed executables
   selected by the fixture, not versions inferred from stored captures.
   Bind the binary to the source commit independently of its version string.
3. Retain raw evidence privately outside the fixture root. Use aliases such
   as `ROOT_RECOVERY`, `BOT_A`, `CHANNEL_A`, `SCOPE_A`, `THREAD_A`, `SESSION_A`,
   `PLUGIN_PROCESS_1` and `PLUGIN_PROCESS_2`. Record start times and exact
   ownership privately; preserve identity relationships in sanitized copies.
   Identify the operator's allowed configuration files and record their
   existence, hashes, modification times and permissions before/after; stop
   on unexpected login or configuration changes. No production root is used.
4. Copy the merged example executable `marker` and its adjacent
   `hataori-plugin.json` into the disposable fixture unchanged. Record their
   SHA-256 values and executable permission. Compute the configured hash from
   the executable bytes, not the manifest. Check Python 3 is on the fixture's
   PATH. Keep the manifest's `id: marker`, version and protocol unchanged.
   Use an absolute executable path **only in the private fixture config**.
5. In the separately authorized disposable config, prepare this plugin entry
   alongside the operator's existing valid fixture driver/agent/scope config:

   ```json
   {
     "id": "marker",
     "path": "<private absolute fixture executable path>",
     "sha256": "<SHA-256 of that executable>",
     "scopes": ["<fixture scope key>"],
     "conversation": true,
     "settings": {
       "rewrite": "REWRITE-ME",
       "with": "[rewritten]",
       "cancel": "CANCEL-ME",
       "stop": "STOP-ME",
       "record": true
     }
   }
   ```

   This is a template, not a runnable complete config or a change authorized
   by #2382. Omitted operations/events/hooks use the manifest's lists:
   `Threads`, `Events`; `thread_created`, `turn_started`, `input`, `text`,
   `turn_ended`, `post_sent`; `before_agent_run`, `message_sending`.
   `post_cancelled` is not in that event grant: observe it as the owner.
   Keep the default failure policies: unavailable `before_agent_run` blocks
   new input, while unavailable `message_sending` skips the handler. Do not
   add control operations, plugin people entries, timeout overrides, external
   tokens or fake-test backoff knobs. In `NO_CONVERSATION` only, explicitly
   set this entry's `conversation` to **false before its daemon starts**;
   the unchanged manifest still asks for it. Never modify a running instance
   to switch these cases.
6. With `fixture_root` bound privately to this run's verified new root, start
   only its foreground daemon, capturing its log without dumping environment:

   ```sh
   hataori run --root "$fixture_root"
   ```

   Wait for `plugin started`, `marker: connected; the daemon speaks`,
   `marker: threads`, `marker: reading events after` and `marker: caught up`.
   Save complete files from `state/plugins/marker/`: `position`,
   `events.jsonl` (handled position/kind pairs), and `received.jsonl`
   (primary-connection requests/responses and received event lines).
   This is not a full wire capture: the example does not record either
   connection's hello, the initial Events acknowledgement, or requests skipped
   on the event connection before streaming. Audit those limitations against
   the tested source as described in G. `record: true` is
   essential; stdout alone cannot prove text absence or exact handling.
   Capture owner events from before the first test input through the final
   post and plugin catch-up:

   ```sh
   hataori events --root "$fixture_root" --after 0 --follow
   hataori thread --root "$fixture_root" "$thread_number"
   ```

   Run the thread query after the fixture thread exists. Events are JSON
   lines; the CLI omits the stream's `caught_up` sentinel, whereas the plugin
   logs and records it. Save a final non-following owner snapshot as well.
   Keep these owner observations separate from plugin-visible data.

## Actions, observations and required proof

### R: kill/restart during a real accepted turn

1. In `RECOVERY`, send an authorized ordinary order in Discord to the fixture
   repository. Ask the real agent for a short progress message, a harmless
   30-second wait in that repository, another progress message, a second
   30-second wait, then a unique final reply `RECOVERY-DONE`. No production
   command or network operation is needed. Confirm owner `input` and
   `turn_started`, the same active session/turn, and the plugin's record of
   that turn start.
   Do not send a new input during plugin downtime: that would exercise the
   default input refusal instead of survival of an already accepted turn.
2. Identify the exact Python child from this fixture daemon's latest
   `plugin started` entry; verify OS process start identity and its fixture
   executable/run ownership. The runner executes a verified copy under
   `state/plugin-run/marker/exec-*` through its Python shebang, not the
   configured original path. Privately check the daemon/child relationship,
   plugin PID/PGID/start time and that run copy's executable hash against the
   configured bytes, without dumping environment. Never select a PID by name
   alone or signal the daemon, agent, other plugin or a reused PID. Record a before snapshot and
   timestamps. A controlled backlog can be made by SIGSTOP of **only that
   verified Python child** while the first bounded wait is running:

   ```sh
   kill -STOP "$plugin_pid"
   ```

   Confirm it is paused, copy its stable files, and require complete JSONL
   records. Let `P` be the greater of its numeric `position` and the largest
   handled position in `events.jsonl`: the example resumes from that maximum.
   The two can differ if the process stopped between handle and keep. Preserve
   both values; never edit them or a partial record to make a run pass.
3. Observe at least one owner event of a granted kind beyond `P` (for example
   the second progress `text`) while the plugin remains paused and the real
   turn is still active. This makes the missed-event set nonempty without a
   runtime change. Reverify the same child, then kill **only it**:

   ```sh
   kill -KILL "$plugin_pid"
   ```

   Observe its exit and the daemon's automatic start of a new Python process
   with a different start identity. Do not launch a second manual copy. The
   normal first backoff is one second; the fake test's four-second override
   is not an operator flag. A direct SIGKILL without the pause also suffices
   if a nonempty missed-event set is actually observed. If no event was
   missed, or the turn finished before the kill, this attempt cannot pass R;
   retain it and schedule a new labelled fixture attempt.
4. Record the successor's `reading events after P`, `caught up`, eventual
   final `position` and complete handled ledger. Let `Q` be a fixed final
   owner-event boundary after `turn_ended` and its final chat post. Wait until
   the plugin has handled every granted event through `Q`. Positions are
   instance-global and may have gaps: compare only the allowed scope and six
   granted kinds, excluding `caught_up`. With the isolated single thread,
   compare the owner's ordered `(pos, kind)` list through `Q` with the full
   `events.jsonl` through `Q`: they must be equal, with no duplicate position.
   The suffix beyond `P` must occur once in the combined pre/post ledger,
   including every event created during the pause/exit/restart interval.
   Correlate received-event lines and resume position too; do not count hook
   requests or raw reception as handled side effects.
5. Require the original real turn to end once with `outcome: completion`,
   the same session/turn identity, and its intended `RECOVERY-DONE` reply in
   Discord once. Daemon and agent remain alive across the plugin failure.
   Preserve owner events, both ledger snapshots, resume/catch-up and process
   timeline, and chat transcript. This demonstrates this example's durable
   record across a process kill; it is not a claim about power loss or every
   plugin's arbitrary external side effects. A malformed/truncated capture,
   missing event, duplicate or interrupted turn is a failure, not a repaired
   or inferred PASS.

### H: rewrite, cancel, and refuse before acceptance

Use fresh `HOOKS` with `conversation: true` and the explicit settings above.
First create its thread with a neutral ordinary order and wait for its reply.
Send H1–H3 sequentially as follow-ups there: an initial order can also produce
a bot prompt mirror, which must not be mistaken for the agent's final post.
Wait for plugin readiness before each input and for each turn to finish.

| Case / concrete Discord action | Expected daemon/plugin and chat observation | Required evidence |
| --- | --- | --- |
| H1: ask for exactly `a REWRITE-ME b` as the agent's final answer | Owner agent `text` and plugin `message_sending` input contain `REWRITE-ME`; plugin logs `rewrote a post`; corresponding delivered post and owner `post_sent` text are `a [rewritten] b` | Original agent event, complete hook request, hook outcome log, correlated event/part/link and Discord post; no original outgoing agent post containing the marker |
| H2: ask for exactly `CANCEL-ME` as final answer | Owner agent text exists, plugin logs `cancelled a post`, corresponding outbox message is cancelled with plugin `marker` and reason `the post holds CANCEL-ME`; no matching agent post reaches Discord | Owner `post_cancelled`, `hataori thread` `cancelled` entry, hook/log correlation and complete chat interval; a subsequent ordinary final reply `AFTER-CANCEL` arrives, proving later posts proceed |
| H3: in the existing thread send `Please reply STOP-ME` | `before_agent_run` stops it; Discord replies to that input naming `marker` and reason `the input holds STOP-ME`; no accepted `input` or agent turn for that message | Incoming message/refusal reply correlation, hook request and outcome, owner event interval before/after, and agent observations showing no delivery; then a clean accepted input and reply `AFTER-STOP` |

Distinguish the person's visible request from the bot's outgoing agent post:
the request itself may contain a rewrite/cancel marker. Match the intended
final post by owner event/part/link rather than searching all chat text.
Progress-line edits are also hooked, so record actual call counts and any
additional rewrites/cancellations; do not pretend every turn has one hook.
If the real agent does not produce the requested original text, keep that
attempt and leave the corresponding assertion NOT RUN, rather than treating
absence as a successful cancellation. A matching original post escaping is
FAIL. A service refusal (`post_refused`) is not plugin cancellation.

H3 is an ordinary **pre-acceptance refusal**, not an accepted input later
interrupted/failed. Its original Discord message remains visible, but there
is no corresponding core `input` event or new agent turn. The core's stop log
names the plugin/point/outcome, without input text or reason; the reason is
proved by the chat refusal. For a stopped `Start`, the contract additionally
creates no core/chat thread or workspace; H3 deliberately uses `Send` in an
existing thread. A timeout/disconnection refusal does not satisfy an explicit
marker stop. Correlate the following clean accepted input separately.

### G: complete no-conversation observation

1. Use fresh `NO_CONVERSATION` with `conversation: false` and `record: true`.
   Record the sanitized effective config, unchanged manifest/hash and the
   plugin's actual `plugin_started` grant. Require events **and both hook
   points** to remain enabled; an empty grant or disconnected plugin proves
   nothing. Use only the normal token-bound example connections, never a
   tokenless owner CLI launched as a plugin.
2. Choose a fresh nonsecret synthetic marker such as `PLUGIN-TEXT-CHECK-7c42`
   (replace the suffix for each run), unrelated to the hook-control markers.
   Put it at the very beginning of the first input's first line, within its
   first 80 bytes, then ask the real agent to reply exactly with it. Verify
   owner `hataori thread` JSON `title` actually contains it. Then send a
   follow-up requesting `again PLUGIN-TEXT-CHECK-7c42`.
   Require owner `input`, agent `text` and actual Discord posts / `post_sent`
   to contain it; otherwise the negative test never exercised message text.
3. Wait for the plugin to handle every granted owner event through a fixed
   boundary, and collect full `received.jsonl`, `events.jsonl`, `position`
   and daemon log from startup through that boundary. Reuse R's ownership
   check to kill only this fixture's Python child **after these turns** and
   observe automatic restart, `Threads` listing the existing thread, resume
   and catch-up. This also exercises the title/summary response after the
   marker exists; confirm the owner-visible title still contains the marker
   after restart. Do not delete or rotate any capture between starts.
4. Prove coverage before testing absence: parse the complete recorded files
   from both starts, including the `Threads` result, `plugin_started`, both
   `before_agent_run` and `message_sending` hook requests, and all `input`,
   `text`, `post_sent` events matched by position to owner evidence. Compare
   every granted event through the boundary with the handled ledger; also
   match every daemon hook outcome in the observed interval to a recorded
   request, using point/thread/scope and call counts. For each of the two
   marker-bearing inputs and each corresponding final marker-bearing agent
   post, require its own recorded hook request and successful daemon hook
   outcome in the correlated timeline; unrelated progress hooks cannot
   substitute for a missing target call. The initial `before_agent_run`
   request can lack a thread number because Start has not allocated it yet;
   correlate by scope and the isolated input timeline instead. Require the primary
   request connection, opened before Events, to stay open throughout each
   observed plugin start; connection errors or unexplained missing requests
   leave coverage NOT RUN. Inspect decoded JSON recursively and search the
   complete raw capture for the marker: **zero occurrences anywhere**.
   Text fields must be omitted in hook/event payloads, not merely absent from
   stdout. The manifest intentionally grants only six event kinds; this is
   complete for this example's effective grant, not every possible protocol
   event/operation. A missing hook/event/response is incomplete observation,
   never a negative PASS. Any marker occurrence is FAIL.
5. Document the capture limits separately from the live observations.
   At the tested source, verify `Connection.__init__`, `Plugin.serve` and
   `Plugin.follow`: hellos precede recording; the successful Events
   acknowledgement has no event and is not recorded; pre-stream `op` lines
   are skipped. Check the wire server's successful hello/Events response
   shapes contain only connection metadata, and the dispatcher sends hooks
   to the oldest open non-stream connection. In this example that is the
   primary connection whose requests `serve` records, so matched hook counts
   and continuous primary-connection operation are required above. Do not
   claim byte-complete wire capture. An unexplained skipped request, changed
   routing/response shape, missing recorded payload or unavailable continuity
   evidence blocks G as NOT RUN until separately authorized observation can
   close that gap. Source inspection alone is not a live negative result.

Do the absence check on untouched private captures **before scrubbing**;
scrubbing the marker away would invalidate the proof. Preserve the safe
synthetic marker and event positions in the sanitized evidence so a reviewer
can repeat the same comparison.

## Fixture-scoped stop, retention and scrubbing

Retain failures and account for any paused child first. If a paused process
was not killed, reverify its ownership/start identity and resume only it with
`kill -CONT "$plugin_pid"` before normal teardown. Never signal a PID whose
identity is uncertain. Stop a remaining fixture turn, then close the eligible
fixture thread while retaining its workspace:

```sh
hataori stop --root "$fixture_root" "$thread_number"
hataori close --root "$fixture_root" "$thread_number"
```

Skip stop when no turn is active. Resolve a close refusal only within the
approved fixture flow. Close owned sessions before stopping this foreground
daemon with SIGINT/SIGTERM; daemon shutdown alone can leave agent/session
hosts. Observe `plugin_stopping`, plugin exit and the exit of all run-owned
processes. Do not use global name-based kills, service-manager actions,
`remove`, recursive deletion or workspace resets. Unknown ownership means
retain and hand back to the operator. Keep fixture roots, plugin records,
workspaces and evidence for owner retention review. External bot/token
disposal is a separate operator action.

Compare the before/after agreed user-configuration measurements. A change
is FAIL, missing observations are NOT RUN; do not restore files to manufacture
a pass. Publish only reviewed sanitized copies: remove credentials, tokens,
login material, hostnames, local absolute paths, private user/channel/message/
session identifiers and unrelated text. Replace identifiers consistently with
fixture aliases, keeping positions, ordering, counts, safe markers, hook points,
reasons and actual outcomes. Never publish raw database/config/environment
dumps. Keep the private originals and a scrub-review reference; no fabricated
capture or a claim that preparation executed the parent acceptance is allowed.

## Blank evidence record

Copy for each actual run/attempt. Unknown values stay blank; each result
starts NOT RUN. PASS requires all expected observations; FAIL records a
demonstrated mismatch; a blocked or unobserved assertion stays NOT RUN with
its limitation. Earlier fake tests and this source audit cannot fill live rows.

| Run identity (copy per RECOVERY / HOOKS / NO_CONVERSATION attempt) | Value |
| --- | --- |
| Time / observer / cleanup-owner aliases / authorization reference | |
| Tested commit / binary provenance / version / modified flag | |
| OS / architecture / Python / Claude Code / model / effort | |
| Protocol / manifest version / executable and manifest SHA-256 | |
| Root / bot / channel / scope / repository / thread / session fixture aliases | |
| Config reference / effective grant / safe marker / observation boundary | |
| Process aliases / start identities / pause, kill, restart and exit times | |
| Position before / handled maximum / resume P / final position / boundary Q | |
| #337 final gate / #1312 execution authorization / other remaining holds | |
| User-config inventory and before/after integrity comparison | |
| Private raw / sanitized evidence locations / scrub reviewer | |

Each row must reference its filled run identity above, including tested commit,
versions and labelled disposable fixtures. Copy rows for every retry; retain
failed/incomplete attempts rather than overwriting them.

| Case / run identity reference | Action / expected result | Actual result | PASS / FAIL / NOT RUN | Evidence location / times / positions |
| --- | --- | --- | --- | --- |
| R / RECOVERY | Kill Python during accepted real turn; new process resumes from P, nonempty missed suffix handled once, complete ledger matches owner; same turn completes and final chat reply once | | NOT RUN | |
| H1 / HOOKS | REWRITE-ME becomes [rewritten] in the corresponding outgoing post | | NOT RUN | |
| H2 / HOOKS | CANCEL-ME agent post cancelled with plugin/reason; later AFTER-CANCEL posts | | NOT RUN | |
| H3 / HOOKS | STOP-ME refusal shows plugin/reason; no accepted input/turn; clean AFTER-STOP succeeds | | NOT RUN | |
| G / NO_CONVERSATION | Marker exists in owner input/text/post; complete plugin-visible response/hook/event capture contains none, including after restart | | NOT RUN | |
| Integrity / each run | Agreed configuration unchanged, no login/provider intervention | | NOT RUN | |
| Cleanup / each run | Only verified owned processes stopped; workspace/evidence retained; scrub reviewed | | NOT RUN | |

Overall live verdict: **NOT RUN**. Missing observations / remaining holds:
______. Evidence reviewer / date: ______. Parent acceptance remains pending.

## Offline documentation verification

Review relative paths/heading fragments, config keys, marker behavior, CLI
commands/flags and named test selectors against the baseline; record the
audit on the PR separately from the blank live table. Run `gofmt -l .`
(empty output) and `GOMAXPROCS=4 go vet ./...`. No Go package is touched by
this document, so no local runtime package tests are required; tmux tests
stay CI-only. Docs-only Linux/macOS skips are **skips**, not executed suites
or live acceptance. The landing owner retains merge-result and actual-main
gates. This child does not merge itself or close the parent.
