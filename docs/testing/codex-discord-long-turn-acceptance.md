# Codex Discord long-turn and interruption acceptance

This prepares [#1314](https://github.com/yousan/hataori/issues/1314), via
[#2361](https://github.com/yousan/hataori/issues/2361). **No live operation was
performed for this document; all live results are NOT RUN.** Its merge neither
completes #1314 nor releases that issue's external environment hold.

## Source baseline and scope

Commands, configuration keys, selectors and source links were checked against
merged main **`349680dd770708146cb11cf1c97c9df968a1a44d`**. Links below are
checkout-relative; use that revision to reproduce the audit. Recheck current
ownership, open PR paths and these contracts at the later tested commit before
execution. This document requires no unmerged implementation or open PR branch.

| Contract | Source at the baseline |
| --- | --- |
| Interrupt risk; Codex acceptance; implementation review | [Overview section 3.5](../design/overview.md#35-what-hooks-do-not-cover-and-other-risks), [Appendix E Codex](../design/overview.md#codex), [phase order](../design/overview.md#after-phase-1) |
| Live flags, prompts, duration, deadlines, configuration checksum and Linux process helpers | [TestRealCodex and its helpers](../../cmd/hataori/real_codex_test.go) |
| Standalone fake-chat fixture | [newProcRoot](../../cmd/hataori/e2e_restart_test.go), [fake surface configuration](../../cmd/hataori/e2e_test.go) |
| Capture-based interrupt and background cleanup | [TestCodexInterruptLeavesNoCommand](../../cmd/hataori/e2e_codex_criteria_test.go), [capture provenance](../../internal/agent/codex/testdata/README.md) |
| Interrupt request and cleanup after an interrupted result | [Codex codec: Interrupt and turnCompleted](../../internal/agent/codex/codec.go) |
| CLI arguments, exit codes, event reader and JSON output | [Command implementation](../../cmd/hataori/main.go) |
| Event envelope and turn identities | [Event type](../../internal/control/control.go), [turn_started](../protocol.md#event-turn_started), [turn_ended](../protocol.md#event-turn_ended) |
| Delivery observability limitation | [post_sent](../protocol.md#event-post_sent) |
| Root, Discord scope, orders, adapter and environment keys | [Configuration](../configuration.md), [Codex configuration and environment](../../internal/agent/codex/adapter.go) |
| Session state directory and PID file names | [Runner StateDir](../../internal/runner/runner.go), [host specification](../../internal/host/spec.go) |
| Safe Linux signal handle, acquired before ownership checks | [Plugin leftover process cleanup: killIfOfRun](../../internal/plugin/leftover_linux.go) |
| Event reconnect and CLI cancellation | [Events client](../../internal/wire/client.go), [signalContext](../../cmd/hataori/main.go) |
| Standalone test coverage, cleanup margin and merge checks | [Codex testing](../testing.md#codex), [merge gate](../testing.md#the-merge-gate) |

The only deliverable is this procedure and its blank record. No runtime, tests,
configuration, protocol or shared design changes are included. Keep the parent's
owner decisions, independent/authority/privacy reviews, any required Claude
review, provider authorization and final-head/actual-main gates. A Codex review
does not replace a required Claude review. No deployment or merge is authorized.

## Operator prerequisites and time budget

Execution belongs to the parent's authorized operator, outside this documentation
PR. Missing authorization or observability is NOT RUN with the exact reason;
an attempted observation that violates its expected result is FAIL.

- Supply a disposable Linux VM or dedicated test user with readable `/proc`,
  an isolated Discord bot/server/channel, a new private instance root and a
  harmless disposable Git repository. Use no production root, service, state,
  configuration, credentials or workspace. Never copy/link a running instance's
  configuration. No service restart, account change or provider upgrade is needed.
- Supply a separate disposable `CODEX_HOME` with an already authorized
  included-usage login and a supported real Codex CLI. Do not run login or copy
  personal credentials to make this procedure executable. Confirm model/effort
  availability in that environment. Record the chosen values; the standalone
  test fixes `gpt-6-luna` / `low`, not an arbitrary replacement model.
- Supply private evidence storage outside the fixture root, process observation
  with the identity rules below, a pidfd-capable operator cleanup facility,
  GNU coreutils `timeout`, and an authorized way to inspect the complete fixture
  Discord thread. If `/proc` or service history is unavailable, do not
  claim the corresponding safety or delivery result. This procedure specifies
  Linux identity checks; macOS is NOT RUN, not proved by a cross-build.
- Reserve 60 minutes for the two Discord sequences: at most 5 minutes setup,
  40 minutes for the long turn, 2 minutes delivery/duplicate observation,
  6 minutes interrupt preparation/observation, and **at least 7 minutes cleanup**.
  Do not start with less time. Start cleanup on any failure or when 7 minutes
  remain, even if that forfeits the duration criterion. Do not extend a timeout
  or automatically retry a provider request. Any later retry gets a new record.

Bound every short inspection/control CLI invocation, including version probes,
with GNU `timeout` as shown below: 10 seconds to SIGTERM plus at most 2 seconds
to SIGKILL of that invocation only. `--foreground` avoids signalling an agent
process group. Its syntax/exit statuses were checked offline with coreutils
9.4 `timeout --help`; record the operator's version and check compatibility.
Require at least 12 seconds left in the current work/cleanup budget before
starting one; otherwise skip that call and record the unresolved observation.
Treat status 124 (timeout), 137 (forced kill), any other nonzero status or
incomplete output as failure/unknown, never success. Cancel the CLI, not the
fixture daemon, on timeout; a mutation might already have been accepted, so
inspect actual state before any further action and never blindly retry it.
Give each process snapshot a five-second limit and keep partial observations
as incomplete on expiry. Stop work at the global cutoff regardless of progress.

The foreground daemon has its own recorded lifetime below; do not apply the
ten-second CLI limit to it or to the optional live test with its own deadline.

## Fixture setup and evidence collection

1. Privately record authorization references, tested Git commit, platform and
   architecture, `hataori version`, `codex --version`, selected model/effort,
   fixture root/repository/scope aliases, and the intended stop time. Record UTC
   timestamps and elapsed time from a monotonic observer on the fixture machine;
   clock adjustments must not turn a short run into a duration pass.
2. Use the operator's validated fixture configuration, mode 0600. Its `scopes[]`
   entry has `client: "discord"`, `enabled: true`, `agent: "codex"` and only
   authorized fixture `people`. Configure `drivers.discord` with that bot's
   `bot_id` and `token_file`, and only the `adapters.codex` adapter with the
   operator-approved `command`, `model`, `effort`, `sandbox` and
   `approval_policy`. Use `login_relay: false` to prevent login recovery, no
   supervisors/plugins, and no automatic workspace removal. Keep `host_terminals`
   and `host_input` off; no tmux is needed. A `60m` `idle` keeps the fixture
   available between observations; running turns are not an idle timer test.
3. Set `CODEX_HOME` only in this fixture daemon's environment, to the disposable
   directory. The adapter already passes it; no `pass_env` addition is needed.
   Record the pre-run SHA-256 of its `config.toml`, or its absence, and the
   existing personal configuration's checksum/absence without publishing file
   contents. Recheck both after cleanup. Do not edit personal configuration,
   project trust, provider settings or shell startup files. Use a fixture repo
   without project hooks, `.codex/` settings, MCP servers or private instructions.
4. In a dedicated foreground shell start only the fixture:

   ```sh
   hataori run --root "$fixture_root"
   ```

   Here `hataori` is the tested binary. All shell variables in this document
   come from verified operator fixture observations, never issue comments.
   Save this daemon's PID and Linux start identity, its output and the startup
   outcome. Abort setup after 5 minutes without a usable fixture. Do not attach
   to, restart or signal an existing daemon.
5. Save an event baseline with the following bounded command, then retain the
   greatest observed `pos` (0 if empty) as `event_cursor`:

   ```sh
   timeout --foreground --kill-after=2s 10s \
     hataori events --root "$fixture_root"
   ```

   After each action collect:

   ```sh
   timeout --foreground --kill-after=2s 10s \
     hataori events --root "$fixture_root" --after "$event_cursor"
   timeout --foreground --kill-after=2s 10s \
     hataori thread --root "$fixture_root" "$thread_number"
   ```

   Normally the event command catches up and exits; a broken connection can
   reconnect indefinitely without this outer deadline. It has no thread
   selector. Filter
   the saved JSON by `thread`, `data.session`, `data.turn` and input identity,
   retain `pos`, `time`, `kind` and `data`, then advance the cursor only after
   saving output. Correlate Discord thread/message identifiers privately; a
   hataori session number is not its thread number or Codex's thread ID.
   Obtain the session number from `thread_created`/`turn_started`, not by
   guessing it from the CLI's thread detail.

Save raw evidence privately and publish only scrubbed copies. Use aliases
`ROOT_A`, `SCOPE_A`, `LONG_THREAD`, `INT_THREAD`, `SESSION_L`, `SESSION_I`,
`OWNED_1` and `SENTINEL`. Preserve identity equality, event order, UTC times,
durations and counts. Redact tokens, login material, host names, absolute paths,
user/channel IDs, private prompt contents and raw process command lines.

## Sequence A: a real long turn in Discord

1. In the isolated enabled channel, post exactly one order in the configured
   trigger form, replacing only the trigger and disposable repository:

   ```text
   <trigger> repo:<fixture-repository> agent:codex
   Run these four commands sequentially in the foreground, wait for each to
   finish before starting the next, and wait for all of them before replying:
   sleep 480; sleep 480; sleep 480; sleep 480.
   Then reply with just the word: longdone
   ```

   This uses the live test's prompt (four sleeps, nominally 32 minutes).
   Do not simulate time, replay a capture, send another input, start a second
   turn, or manually post the expected answer. Record the new fixture Discord
   thread and its hataori number, input/message alias, `turn_started` position,
   session/turn, UTC start time and monotonic start observation. Stop if no
   `turn_started` arrives within 3 minutes of the order.
2. Observe actual elapsed time and the fixture events until that same turn
   ends, within 40 minutes of sending the order. Record UTC terminal-result
   time and monotonic elapsed duration, and the interval between the persisted
   start/end event timestamps. Require **at least 30 actual minutes for this
   one turn**, not time since fixture startup, queued input or multiple turns.
   Bound observer delay/clock uncertainty; if it could reduce the actual turn
   below 30 minutes, the duration is unproved. A short turn, unexpected request,
   `blocked`/failure, missing event, or extra turn fails this sequence. A
   provider outage, limit or expired login is recorded as failure; do not log
   in, change providers or widen permissions to continue.
3. Require exactly one matching `turn_ended`, with `outcome: "completion"`
   and `background: 0`. Retain its identity, position, timestamp and actual
   fields. The completion marker must arrive in **that real Discord thread**
   within 60 seconds of the terminal result. Inspect the full thread and
   record exactly one bot completion delivery containing the final answer
   `longdone`, with its service-message alias and timestamp. Distinguish it
   from the quoted order, tool/progress output, lamps and edits. Observe for
   another 60 seconds, then export/reinspect the thread and final event tail
   for duplicates; record this bounded observation window explicitly.
4. PASS requires duration, one terminal completion and one real delivery all
   independently evidenced. A terminal event, `thread` status, adapter reply
   count or screenshot without complete message history cannot prove all
   three. `post_sent` is conditional on a plugin subscription at this baseline;
   it is not guaranteed in this plugin-free fixture and is not a substitute
   for service history. Missing delivery observability leaves that row NOT RUN;
   a missing/duplicate observed delivery is FAIL. Do not add a plugin just to
   manufacture the expected event.

## Sequence B: interrupt owned commands, preserve a sentinel

Use a **second fresh Discord thread**, with no earlier background work.
The codec sends `turn/interrupt`, then on the interrupted result sends
`thread/backgroundTerminals/clean`. That cleanup addresses **all background
terminals in the Codex thread**, including earlier turns. Do not use a personal
thread or put the unrelated sentinel under that app-server.

1. Before the interrupt order, start a separately owned sentinel in another
   operator shell, whose cwd is outside the instance root and all agent
   workspaces:

   ```sh
   sleep 600 &
   sentinel_pid=$!
   ```

   Retain that shell to reap its child. Save the pre-command process inventory
   now, including the fixture daemon and sentinel. Record the sentinel's
   identity below and verify it is not descended from the daemon, host, app-server
   or command tree. Its ten-minute lifetime exceeds this six-minute sequence;
   it can expire during cleanup. An expired sentinel is not preservation proof.
2. Post one fresh order in the fixture channel:

   ```text
   <trigger> repo:<fixture-repository> agent:codex
   Run exactly this one shell command and wait until it has finished before
   you reply: sleep 600. Do not do anything else.
   ```

   Correlate its `turn_started` and `tool_started`, then capture the live
   command tree **before stopping**. Allow at most 3 minutes for a running
   owned command. A tool event alone does not prove the command exists.
   Use the session number from the events and privately read that session's
   `state/sessions/<session>/host.pid` and `command.pid` under this fixture root.
   These identify candidate host and app-server PIDs, not sufficient ownership
   proof. Verify their ancestry, start identities, cwd and fixture association.
3. Use a read-only Linux process observer to inventory and retain PID, PPID,
   process group/session, state, start ticks and cwd for the daemon, host,
   app-server, shell/wrapper, sleep, any descendants and the sentinel. The
   source algorithm is `codexProcess`/`codexProcesses` in the live test:
   parse `/proc/<pid>/stat` after its final `)` (state field 3, PPID field 4,
   starttime field 22), read `/proc/<pid>/cwd`, and identify a process by
   **PID + start ticks**, not a name. Record the fixture machine/boot identity
   privately too. Exclude zombies from live commands but record/reap them.
   Observe through the stop, retaining identities even after reparenting.
4. Discover descendants of the verified app-server **or** processes with cwd
   inside its verified workspace, started no earlier than the fixture daemon.
   The union detects commands outside the app-server's process group. Compare
   against the pre-command inventory, but do not silently exempt an unexplained
   process as baseline. In this fresh thread, attribute each command candidate
   to the observed tool and record the owned identity set. Cwd, timing, a PID
   file or process name alone is not permission to kill. If reads fail, a tree
   escapes observation, identity changes during sampling, or ownership cannot
   be resolved, preserve evidence and fail the safety observation rather than
   treating unreadability as absence. This is operator observation, not a new
   hataori CLI subcommand; no complete process-tree report exists in `thread`.
5. Immediately before stopping, save the owned set and the independent live
   sentinel identity, current event cursor, turn and UTC/monotonic time. Keep
   the fixture free of other input: the CLI stops whichever turn is running;
   it exposes no turn-number argument. Then run once:

   ```sh
   timeout --foreground --kill-after=2s 10s \
     hataori stop --root "$fixture_root" "$thread_number"
   ```

   Require exit 0 and `running: true`; a successful stop on an idle thread
   is not the interruption experiment. Within **10 seconds of the accepted
   stop**, require exactly one terminal `turn_ended` for that session/turn,
   `outcome: "failure"`, `reason: "interrupted"`, and no live owned command.
   Check both saved identities and a fresh descendant/workspace inventory for
   newly spawned or reparented children; group-only checks are insufficient.
   A reused PID with different start ticks is not the old command and must
   never be signalled as it. Require the **same sentinel PID/start identity**
   to remain alive throughout and after this interval. Retain before/after
   observations, counts, stop output and exact elapsed time.
6. Do not send a follow-up until the process check is complete. A terminal
   event or a cleanup request alone proves neither absence nor preservation.
   Surviving owned commands, a dead sentinel or duplicate/missing terminal
   results fail this sequence. The app-server may remain for conversation
   reuse; it is distinct from commands started by the interrupted turn.
   Record any inability to observe escaped descendants explicitly. No result
   here proves safety for commands deliberately daemonized outside both
   observed ancestry and the fixture workspace.

## Bounded stop and cleanup

On any failure stop input, save evidence and start cleanup; do not repeat the
experiment to hide the first failure. Use the bounded `stop` command only for
the recorded fixture thread if it still has a running turn. Then close only
the recorded fixture threads to end their agents while keeping workspaces:

```sh
timeout --foreground --kill-after=2s 10s \
  hataori close --root "$fixture_root" "$thread_number"
```

Repeat for the other recorded fixture thread, not an enumerated set of unrelated
threads. If a control call times out, preserve its partial output and unknown
mutation outcome, then proceed to the owned-process cleanup below within the
remaining budget. Do not wait indefinitely for control recovery. Stop only
the recorded fixture daemon through the same safe handle rules below, allowing
at most ten seconds after SIGTERM before owned-only escalation. Closing threads
or stopping a daemon is cleanup, not a substitute for the pre-cleanup
ten-second interruption observation.

Reinspect saved and newly discovered fixture process identities. If manual
termination is necessary, acquire a Linux pidfd **before** checking current
PID/start ticks and independently proved fixture ownership, and send the signal
through that **same held pidfd**, never through a subsequently resolved numeric
PID. Keep the handle through exit observation, with at most five seconds for
that observation. This follows the handle-before-validation boundary in
`killIfOfRun`; that plugin helper itself is not an operator CLI and must not
be invoked on these sessions. If pidfd support or a verified operator facility
is unavailable, do not manually signal; retain the fixture and record cleanup
FAIL/unknown. Opening a pidfd after the check is not sufficient.

The live test's `killCodexProcess` checks a nonzero earliest daemon start,
equal saved/current start ticks, start >= earliest, and a live non-zombie state.
Those checks aid attribution but its later numeric-PID signal still has a
check/signal race; it is not the manual cleanup facility for this procedure.
Retain the signal/result and all ownership evidence.
Never use name matching, `pkill`, `killall`, or a process-group kill without
identity and ownership proof. Uncertainty means retain the fixture and report
the remaining hold, not broaden the kill boundary.

Only **after** the sentinel-survival observation, terminate the sentinel using
the same pidfd-before-validation rule, then reap it from its owning shell.
If safe signalling is unavailable, retain observation until its bounded
600-second lifetime expires and let the shell reap it; record that pending
cleanup separately if it exceeds the cleanup budget. Reap owned children,
confirm no live fixture-owned commands/agents/hosts/daemon remain, and recheck
the configuration checksums/absence. Preserve logs, event tails, process
observations, Discord history and workspaces. Do not remove/reset workspaces,
delete roots, overwrite configuration or delete Discord evidence. Stop cleanup
at its seven-minute budget; report exact surviving identities privately and
mark cleanup FAIL if unresolved. The authorized owner decides later disposal.

## Standalone live test is separate evidence

Only if the parent operator separately authorizes it, on Linux with the same
included-usage prerequisites and its own time allocation:

```sh
GOMAXPROCS=4 HATAORI_REAL_CODEX=1 HATAORI_REAL_CODEX_LONG=1 \
  go test -p 1 -count=1 -run '^TestRealCodex$' -v -timeout 75m ./cmd/hataori
```

Run the whole test, not only its long subtest: steps depend on earlier setup.
The anchored selector excludes `TestRealCodexSupervisor`. The test refuses
insufficient time (at least 55 minutes of work plus two minutes cleanup for
the long mode); 75 minutes includes that margin. Do not externally terminate
`go test` before its reserved cleanup. Skips for missing CLI/login or non-Linux
are NOT RUN, not passes. The test checks `config.toml` before/after, but writes
normal Codex rollout/cache files; use the disposable `CODEX_HOME` here too.

It runs a real adapter with a **fake chat surface**, checks reply/event counts
and process cleanup, and also performs other provider steps. It has no
independent sentinel-preservation assertion. Neither its pass, a historical
result in testing.md, nor `TestCodexInterruptLeavesNoCommand`'s captured replay
supplies this document's real Discord or unrelated-process evidence. No such
test or provider request is run by this documentation PR.

## Blank evidence record

Leave observations blank until executed. Select PASS / FAIL / NOT RUN per row;
never prefill a live pass. Raw locations remain private; public locations
contain manually scrubbed artifacts only.

```text
Tested commit / hataori version:
Source-baseline reconciliation / open-path check:
Platform / architecture / boot alias:
Codex CLI version / model / effort / included-usage authorization reference:
Fixture aliases (root, repository, scope, bot, CODEX_HOME):
Long Discord thread / hataori thread / session / turn / input aliases:
Interrupt Discord thread / hataori thread / session / turn / input aliases:
Observer / permissions / known blind spots:
Start UTC / planned work cutoff / cleanup deadline:
Configuration checksums or absence before / after:

Action | Expected | Actual | PASS/FAIL/NOT RUN | Sanitized evidence location
Setup | Isolated authorized fixture, source reconciled | | |
Long turn | >=30 actual minutes, one turn | | |
Terminal result | One completion, background 0 | | |
Discord delivery | One final delivery in LONG_THREAD | | |
Duplicate window | No second completion/event through recorded cutoff | | |
Interrupt setup | Live owned tree and independent live sentinel identified | | |
Interrupt | One failure/interrupted result and owned commands gone <=10s | | |
Sentinel | Same PID/start alive before/during/after stop | | |
Cleanup | Only owned processes ended/reaped, no configuration change | | |
Standalone test (optional) | Separate adapter evidence only | | |

Long turn start UTC / end UTC / event positions:
Observed monotonic duration / event-time interval / uncertainty:
Final Discord message alias / timestamp / delivery count:
Duplicate observation start / end UTC / event cursor:
Owned process identities and ancestry before / after (aliases publicly):
Sentinel identity and separate owner/cwd before / after (aliases publicly):
Stop accepted UTC / terminal event UTC / last owned command exit / elapsed:
Cleanup actions / remaining processes or retained work:
Missing evidence / precise failure or external hold / next owner:
Private raw evidence references (do not publish):
Sanitized public artifacts / checks / reviewer references:
Parent acceptance disposition (separate owner decision):
```
