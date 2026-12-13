# tmux start, exit and server-loss acceptance procedure

This is preparation for [#1307](https://github.com/yousan/hataori/issues/1307),
delivered by [#2336](https://github.com/yousan/hataori/issues/2336). No live
experiment was run for this document. All live results below are **NOT RUN**.
It neither completes #1307 nor the terminal-holder integration in
[#394](https://github.com/yousan/hataori/issues/394).

## Source baseline and scope

Configuration, commands, file names and test references were checked against
merged main **`a5f1fcd3c08934f34bc528b2b728464b3a694f26`**. The foundations
#402 and #933 / PR #1250 are merged. No open implementation prerequisite is
needed for this documentation. Before executing, check the current issues,
open PR paths and the chosen tested commit again; stop and update the procedure
if its contracts differ. In particular, this does not include PR #2329's
fixture-lifetime work.

| Contract | Source at the baseline (repository-relative links) |
|---|---|
| Parent criteria: start, continue, question, restart, sleep, stop, trust dialog; identical launch environment; exit and server loss | [Overview Appendix E, terminal holders](../design/overview.md#terminal-holders-and-sessions-people-started) |
| Instance root, configuration permissions, `holder`, adapter `command`, `hataori`, `pass_env`, `idle`, orders | [Configuration](../configuration.md) |
| CLI argument order and JSON output | [Command usage](../../cmd/hataori/main.go) |
| Default server and `hataori-<instance>-<session>` prefix | [Daemon wiring](../../cmd/hataori/daemon.go) |
| Window reference: socket, server PID, pane; owned process identity | [tmux holder](../../internal/holder/tmux/tmux.go) |
| `remain-on-exit`, raw pipe before launch, exact exec environment, exit record | [Start and record implementation](../../internal/holder/tmux/started.go) |
| `state/sessions/<session>` and `held.json` lifecycle | [Runner](../../internal/runner/runner.go), [held sessions](../../internal/runner/held.go) |
| Fixture database path and session/provider identity columns | [Store](../../internal/store/store.go), [schema](../../internal/store/migrations.go) |
| Status JSON (`exited`, `code`, `signal`, `stopped`, `relay`) | [Host status](../../internal/host/spec.go) |
| Launch environment filtering and trust recognition | [Adapter launch](../../internal/agent/claudecode/adapter.go), [trust screen](../../internal/agent/claudecode/screen.go) |
| Existing fake-agent checks, including process cleanup | [tmux end-to-end tests](../../cmd/hataori/e2e_tmux_holder_test.go) |
| CI filtering, tmux restrictions, merge-result run and reviews | [Testing and merge gate](../testing.md#the-merge-gate) |

The source links track this checkout; use the named commit when reproducing
the source audit. The tests `TestTmuxHolderStartsTheSession`,
`TestTmuxHolderEnds` and `TestTmuxHolderStopWhileScrolledBack` use a fake agent
and fake chat surface. They are background evidence, not real trust-dialog,
provider, account or service proof. Run tmux tests in CI only. No test fixture,
protocol, provider adapter or runtime change is part of this deliverable.

## Execution authorization and refusal conditions

Execution waits for #1307's owner to supply an authorized isolated bot/scope
and real-agent included-usage environment. This document grants no account,
provider, spending, deployment or production permission. Use a disposable VM
or dedicated OS user with no unrelated processes, tmux server or work. The
production daemon and personal tmux sessions must be outside that boundary.

Use a new private instance root and a fresh throwaway `CLAUDE_CONFIG_DIR`,
never an existing personal configuration or a symlink to one. The operator
supplies the approved test login without copying production credentials or
changing provider/account policy. Refuse if this cannot be done. No login or
paid call is required to prepare/review this document.

Stop before any destructive step if ownership, process identity, socket,
server PID, fixture contents or authorization is uncertain; preserve evidence
and ask the owner. Never use a session/window name or pane ID alone as proof.
Do not use broad process matching, an unqualified `tmux kill-server`, workspace
removal/reset, or recursive deletion. Unexpected windows, splits, processes,
untracked files, stashes, nested repositories or unpushed work require retaining
the fixture and reporting the discrepancy. A timeout is FAIL (or NOT RUN if
the prerequisite was absent), never inferred success.

Retain #1307/#394's recorded owner decisions, independent implementation and
authority/privacy reviews, provider authorization, protocol version/golden
requirements wherever applicable, and normal final-head/actual-main CI and
acceptance gates. Documentation approval is not execution authorization or
parent acceptance. A required Claude review remains pending until supplied;
a Codex review or fake test cannot substitute for it.

## Setup and private evidence

1. Record the tested Git SHA, hataori version, OS/architecture, installed real
   Claude Code CLI version, tmux client version (`tmux -V`), and later the
   **running server** version (`#{version}`, minimum 3.2). Record the tmux build's
   utempter status if known; otherwise write unknown. Do not assume client and
   server versions match. Record owner authorization references and the fixture
   boundary privately; publish no host names, absolute local paths, IDs or tokens.
2. In the dedicated user's shell, outside tmux and outside an agent session,
   arrange that `TMUX`, `TMUX_PANE` and `HATAORI_HOST_SOCKET` are absent. Verify
   there is no existing default server before starting; do not kill one to make
   room. Use a clean tmux configuration, with no user/server hooks, and record
   that fact. The public `holder` setting uses the user's **default server**;
   there is no JSON server/socket selector. The tests' `tmuxServer` hook is not
   a production option. Do not try to isolate a daemon by attaching it to `-L`.
3. Prepare an owner-only evidence directory outside the fixture instance root
   (`umask 077`). Retain raw observations there; only manually scrubbed copies
   may be published. Use aliases such as `ROOT_A`, `SERVER_A`, `SESSION_A` and
   `PANE_A` consistently across captures. Keep equality/difference relations,
   event sequence numbers and status codes; redact credentials, prompts with
   private content, user/channel IDs, paths and account details. Never publish
   full environments, launch JSON, process listings or credential files.
4. Prepare two fresh instance roots, run sequentially: host baseline A and tmux
   B. Use the owner's validated [configuration](../configuration.md) for the
   isolated scope and harmless fixture repository, changing only `holder` from
   `"host"` to `"tmux"` between otherwise equivalent runs. Configure the same
   real terminal adapter under `adapters.claude-code`; Codex's pipe adapter
   always uses the own host and cannot prove this criterion. In that adapter,
   `hataori` names the tested binary, `command` names the launch observer below,
   and the fixed environment list already passes `CLAUDE_CONFIG_DIR`. Set it in
   the test daemon's shell to the throwaway directory. Keep config mode 0600.
   Leave `host_input` off; `host_terminals` is not needed to launch a holder.
   Choose and record `idle` long enough for each observation, with a separate
   short-idle run when testing sleep. Do not enable supervisors or other scopes.

For an exact environment observation, the operator prepares an executable
Python 3 script as the adapter's `command`, replacing the two fixture paths
below locally. `REAL_CLAUDE` is the installed executable, not this observer.
This observer is test instrumentation, not a configuration feature. Use the
same observer and environment for both runs. It saves private raw launch
environments before `exec`; it does not put them on a command line or modify
the CLI's exit status. Version probes do not count as launches.

```python
#!/usr/bin/env python3
import json
import os
import sys
import tempfile

REAL_CLAUDE = "<absolute fixture real-CLI executable>"
EVIDENCE = "<absolute private evidence directory>"
if sys.argv[1:2] == ["--settings"]:
    fd, path = tempfile.mkstemp(prefix="launch-", suffix=".json", dir=EVIDENCE)
    with os.fdopen(fd, "w") as record:
        json.dump({"pid": os.getpid(), "env": sorted(os.environ.items())}, record)
os.execv(REAL_CLAUDE, [REAL_CLAUDE, *sys.argv[1:]])
```

Do not add secrets to this script. Verify its owner-only output and classify
any other CLI probes separately. Compare the complete environments locally,
normalizing **only** each run's `HATAORI_HOST_SOCKET` to a common token after
verifying that it names A's own session host or B's relay for that session.
All other names/values must
match; investigate any difference rather than silently dropping it. Publish
only the comparison result and nonsecret variable names. If exact parity
cannot be established, mark FAIL/NOT RUN with the reason. Preserve both
observer captures and the private launch specifications (`host.json` for A,
`tmux-exec.json` for B) to distinguish instrumentation from launcher differences.
Require each observer capture to match its own launch specification as well;
interpreter locale coercion or another observer-induced change invalidates
the environment observation and must be corrected before repeating it.
The tmux process's environment is not the agent's: `hataori exec` replaces it
with the launch specification, so `TMUX_PANE` in an agent shell is not proof
of which pane it owns.

## Start, trust, continue and exit

Here `hataori` means the tested binary on the fixture's PATH. `fixture_root`,
`thread_number`, `session_dir`, `fixture_socket` and `fixture_pane` are shell
variables populated from verified fixture observations, never from public
comments. Keep command output private until scrubbed.

1. Start only the fixture daemon in the foreground with
   `hataori run --root "$fixture_root"`. Save its PID and start identity for
   cleanup. From the authorized isolated chat scope, post an order in the
   configured trigger form: `<trigger> repo:<fixture-repository> agent:claude-code
   <harmless prompt>`. Use a new workspace without pretrusted project settings,
   hooks, plugins, MCP servers or instructions. Expected: one new thread and
   one real CLI launch. Record the thread with
   `hataori thread --root "$fixture_root" "$thread_number"`. That CLI output
   does not expose the session number. On the fixture database only, correlate
   `thread_id`, **hataori session** `id` and provider `agent_session_id` using
   the read-only query below; select the row for the verified thread and run.
   Do not substitute the thread number for the session number. SQLite CLI is
   an operator-side prerequisite for this query, not a hataori command.

   ```sh
   sqlite3 -readonly "$fixture_root/state/hataori.db" 'SELECT id, thread_id, agent, agent_session_id, state FROM sessions ORDER BY id;'
   ```
2. Record the real folder-trust dialog from the terminal's first output and
   its resolution through hataori, without manually pretrusting the directory
   or typing Enter into tmux. Expected: the recognized safe dialog is handled,
   SessionStart arrives and the harmless prompt receives one answer. A login,
   onboarding or unknown dialog is not a trust pass. Do not bypass an unknown
   dialog or approve project settings to force progress. Missing trust output
   is NOT RUN for that criterion. Repeat in the fresh A/B workspaces. Preserve
   each session's `terminal.log` and SessionStart in its `events.ndjson` from
   `state/sessions/<session>/`, privately, then sanitize reviewable excerpts.
3. For B, read `state/sessions/<session>/held.json` privately before exit.
   It must say `Holder: "tmux"`, `Owned: true`; decode its string-valued `Ref`
   JSON to obtain `socket`, `server`, `pane`, `dir`, and retain `Process` from
   the outer object. Correlate with:

   ```sh
   tmux -S "$fixture_socket" list-panes -a -F '#{socket_path} #{pid} #{version} #{session_id} #{session_name} #{window_id} #{pane_id} #{pane_pid} #{pane_tty} #{pane_dead}'
   ```

   Expected: one agent pane in `hataori-<instance>-<session>`, exact socket,
   server PID and pane match, a live owned agent process, and `host.json` has
   `relay: true`. Distinguish hataori session, provider session, tmux session,
   window, pane and process identities in the record; names and TTY alone are
   insufficient. Retain the first-output capture and relay-ready evidence.
4. Compare the A/B launch environments as above. Send a harmless follow-up and
   a question/answer exchange through chat. Expected: the same provider session
   continues and each turn ends once. Record Phase 1 restart, sleep/resume and
   stop separately: restart only the recorded fixture daemon during a turn;
   wait past the configured idle period and send a follow-up; interrupt a
   harmless long-running tool with
   `hataori stop --root "$fixture_root" "$thread_number"`. Expected: replies
   and end events once after restart, conversation retained after sleep, and
   interrupted turn/tool gone within ten seconds after an accepted stop.
   These checks remain separate rows even when #1307's narrow evidence run
   does not execute the complete Appendix E matrix.
5. On a fresh live B session, retain its identities and use the installed real
   CLI's normal exit action in the verified fixture pane (record the action
   and expected exit code for that CLI version). Do not send the fake agent's
   chat text `exit` or claim its hard-coded status 3 as real evidence. Observe
   `#{pane_dead_status}`/`#{pane_dead_signal}` if available before removal and
   preserve `tmux-status.json` from that session directory. Expected: `exited`
   is true and `code` matches the normal exit (or -1 with the observed signal);
   the relay's `status.json` alone does not prove the agent's exit. If the dead
   pane disappears before observation, say so; require the persisted agent
   status and independently known exit action/result, without inventing output.

## Separate disposable-server loss and pane-ID reuse

Use a fresh B fixture with no other sessions. First agent pane must be `%0`;
otherwise stop and retain the fixture rather than deleting windows to renumber
it. Suppress additional chat input during this sequence. Choose idle longer
than the observation window. Temporarily pause only the fixture daemon below
to make old-reference/new-server overlap observable; the server and agent
remain running until the explicitly scoped server kill.

1. Save `held.json`, the private session/process identity, event cursor and the
   complete pane inventory from the command above. Store the old socket/PID
   and pane separately from variables used for the replacement. Expected:
   exactly the recorded fixture pane, server version >=3.2, no non-fixture
   windows/processes/work. Verify server PID/start time and agent process group
   against private process inspection. Never infer ownership from a prefix.
2. Recheck the fixture daemon PID/start identity, arrange a second operator
   shell that can resume that same process on failure, and pause it with
   `kill -STOP "$fixture_daemon_pid"`. Confirm its stopped state and that
   `held.json` still equals the saved old reference. Never pause a shared or
   production daemon. On every subsequent failure, reverify its process
   identity and resume it with `kill -CONT "$fixture_daemon_pid"` before
   cleanup. Do not send control-API requests while it is stopped.
   Immediately recheck the pane inventory and old server identity. Set
   `old_server_pid` only to the verified numeric PID. Kill only that server,
   with a tmux-side PID guard (the enclosing isolation must exclude concurrent
   users; the PID check alone cannot make an unrelated server disposable):

   ```sh
   tmux -S "$fixture_socket" if-shell -F "#{==:#{pid},${old_server_pid}}" 'kill-server' 'display-message -p REFUSED-server-changed'
   tmux -S "$fixture_socket" has-session
   ```

   Expected: the old server exits; `has-session` fails and its recorded process
   is gone. A refusal, surviving process or uncertain socket blocks the next
   step. Never signal a PID that has been reused.
3. Create a harmless replacement on the **same socket** after proving the
   old server is gone, while the fixture daemon remains paused:

   ```sh
   tmux -S "$fixture_socket" -f /dev/null new-session -d -s acceptance-replacement -P -F '#{socket_path} #{pid} #{session_id} #{pane_id} #{pane_pid}' 'exec sleep 600'
   ```

   Expected: a different server PID/start identity, same socket and same pane
   `%0`; save the new pane/process identity and full inventory. While that new
   pane is alive, read the original `held.json` again and require it to equal
   the saved old reference. Save this observation bracketed by replacement
   inventories showing the same new server/pane/process still alive. These
   observations must prove the old reference and new same-ID pane coexisted.
   If the pane ID
   differs, PID identity is uncertain, or the replacement ends before checking,
   mark the reuse check NOT RUN/FAIL, not PASS. If the old reference was already
   released or coexistence cannot be proved, the reuse row is **NOT RUN**;
   untouched replacement panes alone cannot pass it. Record all timestamps.
   The fake test directly calls `Holder.Alive` with the old saved reference
   after creating the replacement; it does not synchronize daemon release.
4. Reverify the paused fixture daemon's PID/start identity, resume it with
   `kill -CONT "$fixture_daemon_pid"`, and confirm it is no longer stopped.
   Observe `hataori events --root "$fixture_root" --after "$event_cursor"`
   and `hataori thread --root "$fixture_root" "$thread_number"`. Expected:
   exactly one state transition to `asleep` with reason `interrupted`, no
   replacement session adoption or new provider launch; old `held.json` is
   removed, old agent/process group is gone, and the replacement pane/process
   remains untouched until fixture cleanup. Allow 30 seconds after resume, recording actual
   latency and event sequence. An API error or unreadable state is not a pass.
   Save the coexistence evidence, before/after replacement inventories, the event and absence of the old
   reference. Do not send a follow-up until this evidence is complete: a later
   deliberate resume is a new launch, not adoption of the replacement pane.

## Cleanup and result record

First resume any still-paused fixture daemon, after rechecking its process
identity, as described above. Close only verified fixture threads with
`hataori close --root "$fixture_root" "$thread_number"`; verify their agent
groups are gone and non-agent panes are preserved. Stop only the recorded
fixture daemon after checking its PID/start identity. For each disposable
server still alive, repeat the inventory/ownership checks and the guarded
socket-specific kill using **that server's current recorded PID**, never the
old PID for the replacement. Verify its processes ended. If anything unexpected
remains, retain it and report; do not escalate to broad kills. Retain the
fixture directories and private evidence for owner review. No directory
deletion, reset, credential removal or production cleanup is prescribed here.

Copy and fill these tables for each execution. Leave actual/evidence blank
until observed; use only **PASS**, **FAIL**, **NOT RUN**. A PASS needs evidence
for every expected result in that row. Keep secret-bearing originals private;
paths below refer only to sanitized, reviewable artifacts relative to the
evidence bundle. Record unavailable prerequisites explicitly.

| Execution fact | Value (blank until execution) |
|---|---|
| Tested commit / source-audit commit / date | |
| hataori / real CLI / tmux client / running server versions | |
| OS / architecture / tmux build and utempter known or unknown | |
| Owner authorization references / isolated scope and included usage confirmed | |
| Fresh private root/configuration; no unrelated work; tmux hooks absent | |
| A/B holder / idle / adapter / observer version; safe environment facts | |
| Hataori thread/session, provider session, socket/server, tmux session/window/pane aliases | |
| Old/new server/process identity comparisons, daemon pause/resume and coexistence evidence | |
| Cleanup inventory / retained artifacts / unresolved conditions | |

| Check | Expected | Actual | Result | Sanitized evidence paths |
|---|---|---|---|---|
| Host A and tmux B real start | One thread/launch/answer; B owned named session and relay ready | | NOT RUN | |
| Fresh-workspace trust A/B | Actual recognized dialog handled through hataori | | NOT RUN | |
| Full launch environment | Exact parity except verified per-session hook socket | | NOT RUN | |
| Follow-up and question | Same provider session; one end per turn | | NOT RUN | |
| Daemon restart | Same live turn finishes; no duplicate replies/end | | NOT RUN | |
| Idle sleep/resume | Process sleeps; follow-up retains conversation | | NOT RUN | |
| Stop | Accepted interrupt ends tool within ten seconds | | NOT RUN | |
| Real CLI exit | Known exit matches persisted agent status | | NOT RUN | |
| Disposable server loss | Only recorded server killed; old agent gone; asleep/interrupted once | | NOT RUN | |
| Same-ID replacement | Proven overlap with old reference; different server, same socket/pane; no adoption or mutation | | NOT RUN | |
| Cleanup | Only fixture processes stopped; work/evidence retained | | NOT RUN | |

Attach existing fake/CI evidence in a separately labeled background section,
with its exact tested SHA and run links. Do not put it in the live-result cells.
For this documentation PR, verify links/Markdown, `git diff --check`,
`gofmt -l .` and `GOMAXPROCS=4 go vet ./...`; there is no touched Go package
to test locally. Keep the repository's documented docs-only CI skips explicit;
they are not executed Linux/macOS live proof. Landing still uses the normal
merge gate and required reviews; the landing thread, not this procedure, merges.
