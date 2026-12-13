# Acceptance procedure: real Claude and host-terminal platforms

Preparation for [#1636](https://github.com/yousan/hataori/issues/1636), under
[#190](https://github.com/yousan/hataori/issues/190). This is a procedure and
blank record, not an execution receipt. No browser, real agent, terminal
fixture or platform was exercised to write it. It establishes no platform
support claim and releases none of the parent's external holds.

The parent live run owns `docs/evidence/dashboard-readonly-acceptance/real-agent-platforms.md`.
Do not create that file from this template until the authorized run supplies
observations. Keep #190 and #1636 open; independent Codex/Claude reviews,
final-head CI, the merge gate and containing-main verification still apply.

## Source baseline

All repository commands, configuration keys, routes and test selectors below
were checked against merged `main` at
`349680dd770708146cb11cf1c97c9df968a1a44d` (the baseline). Links refer to paths
present at that revision. Before execution, record the actual source and
binary revisions and reconcile any differences with these sources:

| Contract | Source at the baseline |
| --- | --- |
| Required observations and read-only/action exceptions | [Design §7.2](../design/overview.md#72-dashboard), [Appendix E](../design/overview.md#dashboard-read-only), #1636 |
| Configuration and CLI syntax | [Configuration](../configuration.md#top-level-keys), [Claude adapter](../configuration.md#adaptersclaude-code), [dashboard](../configuration.md#dashboard), [CLI source](../../cmd/hataori/main.go) |
| Discovery commands, foreground process selection, owned-terminal filtering | [hostterm](../../internal/hostterm/hostterm.go), [core host permission checks](../../internal/core/core.go) (`checkHost`, `HostTerminals`, `hostRead`) |
| HTTP list and screen routes | [API](../../internal/dashboard/api.go), [terminal streams](../../internal/dashboard/terminal.go) |
| Browser display and deliberate input paths | [TerminalView](../../web/src/TerminalView.tsx), [HostViews](../../web/src/HostViews.tsx), [attach](../../web/src/attach.ts), [operate](../../web/src/operate.ts) |
| Fixture assertions: discovery, owner/off refusal, non-tmux metadata | [route test](../../cmd/hataori/dashboard_hostterm_test.go), [page test](../../cmd/hataori/dashboard_hostterm_page_test.go) |
| Fixture assertions: keys, queries, requests, reset/asleep | [terminal pane tests](../../cmd/hataori/dashboard_terminal_pane_test.go) |
| Prior synthetic evidence and its byte-observation limits | [Read-only receipt](../evidence/dashboard-readonly-acceptance/readonly-terminal.md) |
| Provider environment and included-usage isolation | [adapter](../../internal/agent/claudecode/adapter.go) (`baseEnv`), [environment contract](../configuration.md#environment-variables), [real-Claude guidance](../testing.md#claude-code) |
| Fixture session shutdown without removing work | [CloseThread contract](../../internal/control/control.go), [close implementation](../../internal/core/close.go) |
| Automatic removal must stay disabled for retained work | [Cleanup configuration](../configuration.md#cleanup) (`remove_closed_after`) |
| Delivery checks and documentation filtering | [Testing](../testing.md#the-merge-gate), [CI workflow](../../.github/workflows/ci.yml), [filters](../../.github/filters.yml) |

The portable discovery implementation invokes `ps` and tmux, not `/proc`.
That source fact is not a successful macOS observation. In particular,
macOS `ps` formatting, terminal discovery and tmux behavior must be measured
on the real Mac; neither a Linux capture nor a cross-build supplies them.

## Authorization and disposable fixtures

Execution belongs to the parent's authorized environment and included
provider usage. This preparation authorizes no service/provider/device
operation. No production instance, deployment, restart of a shared daemon,
live chat test post, login/logout, credential copying or purchase is part of
the procedure. Stop if a step needs any of those.

The operator supplies the following, separately for real Linux and real
macOS. Keep the mapping from aliases to paths, identities and PIDs private.

| Alias | Required fixture |
| --- | --- |
| `SOURCE`, `BIN` | Disposable source checkout and matching hataori binary, with exact commit/build identity. |
| `ROOT-OFF`, `ROOT-ON` | Fresh isolated instance roots and private configuration; no production state or config links. Use them serially. |
| `CFG` | Operator-provisioned Claude configuration with an existing authorized included-usage login; never the person's regular configuration. Do not create/copy credentials here. |
| `OWNER`, `VIEWER` | Separate browser profiles and valid sessions. `VIEWER` has only `control.OpRead` in the fixture scope and is not the owner. |
| `THREAD`, `WORK` | One isolated, real Claude Code thread and disposable working directory, launched through an operator-supplied harness using a fake/local chat surface, not a live chat post. |
| `TMUX` | One explicitly named disposable session/pane on an otherwise empty default tmux server in an isolated OS account/environment. It emits harmless unique markers and records input bytes. |
| `OTHER` | A disposable PTY outside tmux and outside the daemon's process ancestry, with known holder/child identity and input-byte observation. |
| `EVIDENCE` | Private observation directory outside the repository, with raw logs/traces and the fixture inventory; only sanitized extracts are published. |

The production lister uses the default tmux server. The tests' private
`Lister.Tmux` injection is not a user configuration key. Do not point a live
run at an occupied/shared default server, attach to unrelated panes, or
substitute a private socket that the daemon does not discover. If isolation
or a fixture's identity cannot be established, mark its cases `NOT RUN`.

Record a before/after inventory of fixture processes, terminal devices,
tmux server/pane identities and `WORK`'s commits, tracked/untracked/ignored
files, stashes, nested repositories and submodules. Preserve it privately;
do not reset or delete work. Do not enumerate or publish unrelated work.

### Configuration and start

The operator supplies a complete valid instance configuration at
`ROOT/config/hataori.json`, mode 0600. These are overlays to reconcile with
that configuration, not a complete standalone JSON configuration:

```json
{
  "login_relay": false,
  "host_terminals": false,
  "host_input": false,
  "adapters": {"claude-code": {}},
  "dashboard": {"listen": "127.0.0.1:0"}
}
```

Use that overlay for `ROOT-OFF`; use `host_terminals: true` for `ROOT-ON`.
Keep `host_input: false` throughout. `host_input: true` requires discovery
and authorizes a different operation; it is not needed for viewing.
In both complete configurations, omit `cleanup.remove_closed_after` and
verify automatic removal is disabled (its absent default). An inherited
nonzero setting could delete a closed thread's workspace while the daemon
still runs; remove that setting from these disposable configurations before
starting, and recheck it before cleanup. No cleanup/removal test is intended.
`login_relay: false` prevents automatic login-command execution, but does
not turn a missing login into usable provider access. Stop on a login or
usage prerequisite failure. Leave provider credentials and `pass_env`
unchanged. The adapter passes `CLAUDE_CONFIG_DIR` from the daemon.

`ROOT`, `CFG`, `SOURCE`, `WORK` and `THREAD` in commands below are shell
variables supplied from the private fixture inventory; `ROOT` selects only
the current disposable root. `BIN` names its matching executable. Run each
daemon in its own foreground operator terminal, and retain its launch
identity. These are instructions for the future authorized run only:

```sh
git -C "$SOURCE" rev-parse HEAD
"$BIN" version
go version
tmux -V
CLAUDE_CONFIG_DIR="$CFG" claude --version
CLAUDE_CONFIG_DIR="$CFG" "$BIN" run --root "$ROOT"
```

Record OS version/architecture, browser version, `ps` implementation/version
as available, tmux client/server versions and Claude model/effort separately.
Do not assume GNU `ps --version` exists on macOS. The operator obtains the
ephemeral loopback address through the fixture's private startup observation.

In another terminal, `"$BIN" signin --root "$ROOT"` supplies the owner's
single-use private link. Never publish it or record it in screenshots/HARs.
This command cannot create a non-owner session. The operator must supply an
already authorized `VIEWER` session or a clearly labeled local permission
harness; never forge an identity or relax the server's checks. A harness
identity is synthetic permission evidence, not real identity provisioning.
If the viewer/session or real-thread launcher is unavailable, keep those
rows `NOT RUN`; no unsupported CLI `start` command is implied.

The harness supplies a harmless, bounded real-Claude turn, for example
printing a unique marker and waiting briefly before returning a final
marker, entirely within `WORK`. Record its exact input/action privately.
It must supply observable start/output/end events without other external services,
additional chat posts, provider login or unrelated work. Real-agent launch
and usage remain the parent's authorization, not this PR's execution.

## Live sequence (repeat on both platforms)

Start browser Network/stream observation before navigation and record a
monotonic timeline. Redact credentials before exporting any capture. Record
expected/actual separately: an empty screen alone cannot distinguish a
permission refusal from a discovery failure.

For each platform, begin with `ROOT-OFF` and have the fixture harness launch
its real Claude thread. Record that root's `THREAD`, session-host/CLI process
identities and terminal device before A and B1. B2 switches to `ROOT-ON`,
where a new real thread must be launched and A repeated before B3–5 and C.
Never reuse another root's thread number, session or terminal association.
Give the off/on observations separate subrows in the evidence record.

### A. Real Claude state, output and terminal

1. As `VIEWER`, follow `THREAD` in the tree/table and open its tab. Capture
   the corresponding `"$BIN" thread --root "$ROOT" "$THREAD"` snapshots and
   `"$BIN" events --root "$ROOT"` events around the harness's bounded turn.
   Expected: browser state and last output follow the actual events within
   two seconds (Appendix E's read-only criteria), and terminal output follows
   the real CLI.
   Record timestamps, turn identity, terminal markers and final output;
   do not treat a synthetic fixture's marker as the real-Claude result.
2. Compare the browser terminal with the authorized fixture's output capture.
   Check it is this thread's real terminal, not an unrelated host pane or
   conversation-only view. Record absent terminal data as a limitation.
3. Observe `OWNER`'s thread list/state/output in the separate profile. Do not
   click/focus the owner's thread terminal as a display-only experiment:
   on loopback, a permitted owner's first key in the focused terminal opens
   an attachment and keys queue while it opens (`attach.ts`). `host_input: false`
   disables host-pane operation, not thread attachment. The read-only
   thread-input experiment below uses `VIEWER` with `OpRead` only.

### B. Discovery, permission and actual platform commands

For each isolated root, retain its configuration identity and authenticate
fresh sessions for that root. Do not carry a token across the off/on runs.

1. With `ROOT-OFF`, confirm both fixture devices exist independently. As
   `OWNER` and `VIEWER`, inspect the tree/list. The host node itself should
   be absent, so there is no host node to unfold. Expected: no host
   terminal rows and `GET /api/hostterminals` gives fixed 403 `Forbidden`.
   A read of the known fixture pane at `/api/hostscreen?pane=<pane id>`
   gives 404, with no screen data, for both profiles.
2. Follow [Stop and retain](#stop-and-retain) for `ROOT-OFF`, closing its
   recorded fixture thread before stopping its daemon. Start `ROOT-ON`;
   have the harness launch a new real Claude thread and record its distinct
   root/thread/process/PTY association. Repeat A with fresh sessions for
   this root. Verify that its recorded agent PTY is live before testing
   owned-terminal exclusion; absence of any agent PTY is not a passing
   exclusion test. Then repeat discovery as `OWNER`. Expected:
   `GET /api/hostterminals` succeeds and lists `TMUX` and `OTHER`, excluding
   hataori-owned session terminals. Unfold the initially folded host node.
3. Open `TMUX`. Expected: its screen and device/session/window/pane metadata,
   no inferred agent mark, work-state badge or thread-state status. Open
   `OTHER`. Expected: terminal/process metadata only, no terminal screen.
   A foreground command name or tmux activity timestamp is not agent/work
   state. Plugin reports, if present, are reported metadata, not inferred
   work-state proof; do not install plugins for this procedure.
4. As `VIEWER`, expect no host rows, fixed 403 for the list and no screen
   access, even to a known fixture pane. Observe the authenticated
   `GET /api/hostscreen?pane=<fixture pane id>` with the fixture's existing
   browser/harness session; encode the pane id as a query value. Expected:
   404 with no screen data (the list uses 403). Do not put session tokens
   on command lines. Check refusal before opening a stream.
5. Retain the actual discovery argv, exit status, stderr, and fixture-only
   rows from the commands below on each OS. Compare them to the daemon's
   list/metadata and record differences, including missing tmux/server or
   an unsupported `ps` field. The lister prepends `tmux -u` and uses the
   ten-field `paneFormat` in `hostterm.go`; record its exact invocation from
   fixture command observation. The simpler tmux inventory below is only a
   cross-check, not a replacement for that invocation:

```sh
ps -A -o pid=,ppid=,pgid=,tpgid=,tty=,comm=
tmux -u list-panes -a -F '#{pane_id} #{pane_tty} #{pane_current_command}'
tmux -u display-message -p '#{version}'
```

The first command is the implementation's `ps` argv. Sanitize its capture
to fixture rows before publication. No `/proc` command or Linux-only
substitution is part of the Mac procedure. Missing discovery is `FAIL` if
the supplied supported fixture ran and contradicted the expectation;
unavailable/unsupported/unobserved setups are `NOT RUN`, with the reason.
An empty list cannot by itself establish either platform's support.

### C. Display-only keys and terminal-response queries

Before any key attempts, establish both browser observation and independent
fixture input-byte observation. The input recorder must see non-echoed and
control bytes (including Ctrl+C), not merely line-buffered shell output.
Use an operator-supplied raw PTY input recorder or equivalent verified
transport write trace. Record start/end offsets, byte counts and interval;
validate its ability to detect a known byte in a separate disposable control
fixture before the measured interval. Do not send a positive-control byte
to the real agent. A canonical-mode `cat` file, missing echoed text or an
unchanged turn count alone is not comprehensive zero-byte evidence.

1. Begin a quiet interval: no harness sends, chat input, attachment or
   operate connection. Record baseline counters. Test `VIEWER`'s thread
   terminal and `OWNER`'s host `TMUX` view separately; verify `OpRead` and
   `data-operating="off"` respectively, and actual textarea focus.
2. Attempt `typed-keys`, Enter, Ctrl+C, Escape, ArrowUp and Tab. Refocus the
   textarea, attempt inserted text and a paste marker. Record whether paste
   was physical or synthetic (a DOM clipboard event is not hardware proof).
   Expected: zero additional fixture input bytes, no interrupted turn and
   no input-bearing network request or operate/attach WebSocket. Inspect
   URL parameters, headers and bodies as well as request methods; ordinary
   authenticated read traffic is expected.
3. Check response-producing output while unfocused and while focused. The
   reference queries in `terminalQueries` are primary/secondary device
   attributes (`ESC [c`, `ESC [>c`), cursor position (`ESC [6n`), status
   (`ESC [5n`), window size (`ESC [18t`), and foreground/background color
   (`ESC ]10;? BEL`, `ESC ]11;? BEL`). Record which exact bytes reached the
   browser's renderer and when; expected returned input delta is zero.
4. For real Claude, capture queries actually emitted by that CLI and
   correlate with the input observation; do not claim every query family
   occurred. An operator-supplied deterministic output fixture may cover
   remaining query families, but record it as synthetic, separate from the
   real-agent case. If no queries reached the renderer, their rows remain
   `NOT RUN`. A tmux capture is a rendered screen, not raw agent output;
   tmux may consume queries itself. Query output on its PTY does not prove
   query delivery to the browser. Distinguish tmux's own replies from any
   browser-origin input using the observer's source/timeline information.
5. Keep observation through two subsequent host-screen polls (one-second
   default) and after the final visible marker; note the actual duration.
   Record final input offsets/counts and browser requests/stream activity.
   Any unexplained input is `FAIL`; a missing byte observer is `NOT RUN`
   for the zero-byte claim even if network and screen checks pass.

Explicit owner operate/attach actions are outside these measurement windows
and outside this live slice. `POST /api/operate/check`, WebSocket
`GET /api/operate`, thread action checks and WebSocket `GET /api/attach`
have separate authorization paths. An intentional authorized owner input
is not an unsolicited display write. Do not enable `host_input`, attach,
send, answer, stop, take in or release a thread as a negative-input probe.
If the parent separately runs an action check, give it its own authorization,
row and counter interval; it cannot count as display-only evidence.

## Stop and retain

Stop on ambiguous fixture ownership, unexpected input, missing login/usage,
unexpected work changes or a required environment that was not supplied.
Record `FAIL` for a measured contradiction, `NOT RUN` for unavailable
observation, and preserve the evidence; do not retry until green.

Use the thread/daemon shutdown below before switching roots and at final
exit. Retain the same external `TMUX`/`OTHER` fixtures across the off/on root
switch; stop those only at this platform's final exit. Record their
unchanged live identities before the on run. After all measurement windows
for a root end, close only its fixture browser profiles. A running
fixture turn must finish first. While its daemon still runs, confirm that
`THREAD` belongs to the current disposable `ROOT`, automatic removal remains
disabled, and there is no pending input, open question or background work,
then close only that recorded thread:

```sh
"$BIN" thread --root "$ROOT" "$THREAD"
"$BIN" close --root "$ROOT" "$THREAD"
```

`close` ends the fixture's agent and closes the thread while keeping its
workspace; it is cleanup, not a display-only input probe. A running turn,
open question, starting session or pending/background work can refuse it.
Do not force it or substitute `remove`. Verify the recorded CLI and session
host have exited and their fixture PTY is gone using the fixture inventory;
turn completion or a `closed` label alone is not process-exit evidence.
Then stop only this foreground daemon with Ctrl-C in its launch terminal.
Daemon shutdown alone does not stop session hosts or Claude processes.

At this platform's final exit, the operator stops only `TMUX`'s and `OTHER`'s
recorded processes after verifying their current identity against the launch
inventory; a stale PID alone is not authority. Never use a shared tmux
`kill-server`, process-name kill, workspace reset, `remove`, recursive
directory deletion or provider logout. Retain the
roots, `WORK`, input logs and before/after inventories for operator review.
If a thread cannot be closed or a process cannot be verified as stopped,
pause the root switch/exit and hand that exact fixture back to its operator,
recording its outstanding process identities privately. Do not call cleanup
complete or silently leave it running. Confirm unrelated terminals/work were
untouched without opening or capturing their content. Cleanup here is
stop-and-retain, not deletion.

## Blank evidence record

Copy into the parent's evidence file only when executing. Keep actual
results blank until observed; every initial status is `NOT RUN`. Duplicate
rows for separate query families, identity harnesses and repetitions.

| Run field | Value |
| --- | --- |
| Authorization/environment reference (sanitized), date and operator alias | |
| Tested source SHA, binary revision and source reconciliation | |
| OS/version/architecture; ps implementation and available version | |
| tmux client/server; Claude CLI/model/effort; browser; Go versions | |
| Root/config, scope/person, thread/work, tmux/pane/PTY fixture aliases | |
| Real-agent versus synthetic/harness boundaries | |
| Input observer, positive control, offsets/counters and clock correlation | |
| Private raw evidence inventory; sanitized relative evidence locations | |

Each platform cell records `actual result; status; sanitized evidence
location`. The initial cells intentionally contain only `NOT RUN`.

| Case/action | Expected observation | Linux actual; status; evidence | macOS actual; status; evidence |
| --- | --- | --- | --- |
| A: real Claude browser state/output | Matches real events within 2 s; terminal markers from the real CLI | NOT RUN | NOT RUN |
| A: owner list versus read-only viewer tab | Same permitted thread facts; no accidental owner attachment in display-only interval | NOT RUN | NOT RUN |
| B: actual ps invocation | Record argv/status/fixture rows/foreground selection and comparison to discovery | NOT RUN | NOT RUN |
| B: actual tmux invocation | Record client/server versions, exact list/capture behavior and discovered fixture identity | NOT RUN | NOT RUN |
| B: discovery off, owner | No host rows; list 403; screen 404 without data | NOT RUN | NOT RUN |
| B: discovery off, non-owner | No host rows; list 403; screen 404 without data | NOT RUN | NOT RUN |
| B: discovery on, owner | TMUX + OTHER discovered; owned thread PTY excluded | NOT RUN | NOT RUN |
| B: discovery on, non-owner | No host rows; list 403; screen 404 without data | NOT RUN | NOT RUN |
| B: tmux screen and external metadata | TMUX screen; OTHER metadata only; neither inferred agent/work state | NOT RUN | NOT RUN |
| C: thread keys/control keys/insert/paste | Read-only viewer: zero input-byte delta and no input request | NOT RUN | NOT RUN |
| C: host-pane keys/control keys/insert/paste | Owner, operate off: zero input-byte delta and no input request | NOT RUN | NOT RUN |
| C: real CLI queries before/after focus | Identified query bytes reached renderer; zero browser-origin input | NOT RUN | NOT RUN |
| C: deterministic queries (synthetic, per family) | Identified renderer query delivery; zero input delta; no real-agent credit | NOT RUN | NOT RUN |
| Stop/retain and work preservation | Only owned fixtures stopped; work/evidence retained; unrelated work untouched | NOT RUN | NOT RUN |

For each row, append: exact action/command (with aliases), observation
interval, expected/actual, `PASS`/`FAIL`/`NOT RUN`, reason/limitation and
sanitized evidence locations. `PASS` requires the stated observation, not
another platform's result, a skipped test, or an absent screenshot marker.
Never publish raw URLs/tokens, channel/person/session IDs, device paths,
hostnames, credentials, working content or absolute machine paths. Replace
them consistently with fixture aliases; keep raw evidence private.

## Repository verification reference (not live acceptance)

The baseline contains `TestDashboardHostTerminalsRoute`,
`TestDashboardHostTerminalsInThePage`, `TestDashboardTerminalPaneIsReadOnly`
and `TestDashboardTerminalPaneResetAndAsleep` in the source table above.
The first two start tmux fixtures and remain CI-only. The latter two use
fake agents and browser helpers; they cannot discharge a real-Claude or
real-Mac row. This preparation's documentation verification selects no
runtime-package or real-provider test. Delivery still retains the applicable
repository checks and landing thread's merge gate.

Check Markdown structure and relative file/heading links, `git diff --check`,
`gofmt -l .` (empty) and `GOMAXPROCS=4 go vet ./...`. No repository-wide
Markdown checker is configured at the baseline; record the actual checker
used. Hosted documentation filters may skip runtime/build jobs: record
their actual conclusions and never call skips Linux/macOS runtime proof.
