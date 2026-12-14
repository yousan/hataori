# iTerm2 take-in lifecycle acceptance procedure

Prepared for [#2502](https://github.com/yousan/hataori/issues/2502), a
documentation-only cut of [#1281](https://github.com/yousan/hataori/issues/1281).
This is a procedure and blank evidence ledger, not an executed acceptance run.
All live outcomes are **NOT RUN**. The iTerm2 holder and its hook/window
integration are **NOT IMPLEMENTED** at the source revision below.

## Source audit and execution gates

Repository paths, existing commands and the distinctions below were checked
against merged main `0be776cb782cccdd630c7e85f197beef98fc35ec`.
Before execution, record the tested revision, compare these sources again and
update the procedure for any changed contract. Links resolve within the
checkout; the named revision freezes this audit, not a future implementation.

| Contract checked | Source at the audited revision |
|---|---|
| Input, identity, liveness and non-owned Stop contracts | [Holder interface](../../internal/holder/holder.go), [overview 4.3](../design/overview.md#43-the-session-host-and-terminal-holders) |
| Explicit take-in, release, window loss and external directory | [Overview 4.8](../design/overview.md#48-taking-in-a-session-a-person-started), [Appendix E](../design/overview.md#terminal-holders-and-sessions-people-started) |
| Current report/record format is tmux-specific; no iTerm2 selector exists | [Window reports](../../internal/window/window.go), [hook implementation](../../internal/agent/claudecode/windowhook.go) |
| Take-in validation precedes thread creation; external workspace ownership | [Core take-in and removal](../../internal/core/takein.go), [automatic removal candidate exclusion](../../internal/core/close.go) |
| Current runner accepts only tmux; relay, release and closed-window behavior | [Runner take-in](../../internal/runner/takein.go) |
| `version`, `threads`, `thread`, `events --after`, `take --scope`, `release`, `close`, `remove`, with explicit `--root` | [CLI usage and dispatch](../../cmd/hataori/main.go) |
| `host_terminals`, default host holder, throwaway adapter configuration | [Configuration](../configuration.md) |
| Existing action/evidence structure, not iTerm2 proof | [tmux take-in procedure](tmux-take-in-acceptance.md), [tmux start procedure](tmux-start-acceptance.md) |
| Fake-agent lifecycle and no-loss assertions | [Take-in tests](../../cmd/hataori/e2e_takein_test.go), [closed-window tests](../../cmd/hataori/e2e_window_closes_test.go) |
| Confirmed no-write versus possible partial handover | [Holder `NotSent`](../../internal/holder/holder.go), [tmux input tests](../../internal/holder/tmux/tmux_test.go), [Claude refusal tests](../../internal/agent/claudecode/refused_test.go) |
| Documentation-only iTerm2 claims, still unverified | [Appendix B](../design/overview.md#appendix-b-checks-against-the-real-clis), iTerm2 paragraph in overview 4.3 |
| Landing and required reviews | [Merge gate](../testing.md#the-merge-gate) |

The existing tests `TestTakeInAWindowAndReleaseIt`,
`TestTakeInSendsNothingToTheShell`, `TestTakenInWindowClosesAndTheThreadGoesOn`
and `TestTakenInWindowKilled` are structural references using fakes/tmux.
They do not establish an iTerm2 result. No iTerm2 command, API response,
configuration option, reference encoding or capture is invented here.

This preparation has no open prerequisite. Actual capability collection,
implementation and real acceptance retain **#403 before #404**, including
[#1280](https://github.com/yousan/hataori/issues/1280)'s prerequisite discovery
and final **opu-operated disposable Mac** verification. Keep #394/#404/#1281's
original criteria, independent implementation and authority/privacy reviews,
provider authorization, protocol version/golden rules where applicable,
final-head CI, merge-result and actual-main gates. A required Claude review
remains pending until supplied; Codex review cannot replace it. This document
does not complete any parent, authorize live execution or add start-in-iTerm2.

[#1280](https://github.com/yousan/hataori/issues/1280) and its preparation cut
[#2379](https://github.com/yousan/hataori/issues/2379) own the API/paste/identity
capability experiment. This procedure references their issue contracts without
requiring their pending document or repeating their experiment. Python API
enablement behavior, identifier format and its relationship to
`ITERM_SESSION_ID` remain **unverified until #1280 supplies real evidence**.
Documentation about `Session.async_send_text` is not paste-delivery evidence.
Unsupported paste semantics or an unprovable identity mean refusal/non-shipping.

## Fixtures and observations

Future execution requires an operator-supplied isolated instance and chat
scope, a disposable Mac/iTerm2 profile, a throwaway `CLAUDE_CONFIG_DIR`, and a
real CLI environment authorized for the run. Never use personal configuration,
credentials, production instances or existing work. No application launch,
API setting change, installation, account access or capture occurs in #2502.
Do not modify a personal API setting to make a fixture pass. If isolation or
capability instrumentation is unavailable, record NOT RUN and stop.

Use labels `ROOT`, `SCOPE`, `CFG`, `DIR`, `WINDOW_A`, `WINDOW_B`, `AGENT_A`,
`NATIVE_A`, `THREAD_A` and `SESSION_A`. Distinguish terminal session identity,
provider conversation identity, hataori thread/session and process identity;
none substitutes for another. Keep their real mapping private. Set a bounded
observation deadline before each case (including input acknowledgement and
window-loss detection), recording the configured timeout and actual latency.
An elapsed deadline never proves no-write or that a window is gone.

`DIR` must be a disposable external Git repository outside `ROOT`, with an
unpushed commit and an untracked sentinel file. With no remote, its commit is
known to exist nowhere else. Record a private manifest of paths, modes and
file bytes (including ignored files), the sentinel checksum, HEAD, refs,
stashes, nested repositories/submodules if present and their status. Capture
the same observations at every transition below. Use harmless prompts that
request no file writes; unexpected changes fail the preservation check rather
than being silently accepted as agent edits. Do not reset or clean the fixture. Use read-only inspections;
`--no-optional-locks` below prevents status refresh from rewriting the index
and contaminating the manifest comparison.

The following are **existing inspection commands**, not a runnable iTerm2
setup. Populate variables only from verified disposable fixture observations;
`hataori` means the binary for the recorded tested commit. Thread numbers do
not identify native conversations. Keep raw output private until scrubbed.

```sh
hataori version
hataori threads --root "$fixture_root"
hataori thread --root "$fixture_root" "$thread_number"
hataori events --root "$fixture_root" --after "$event_cursor"
git -C "$fixture_dir" rev-parse HEAD
git --no-optional-locks -C "$fixture_dir" status --porcelain --untracked-files=all --ignored
git -C "$fixture_dir" log --oneline --all
```

For every case, retain before/after thread state, event cursor, chat posts,
take-in routing/ownership records and relay status, plus the window identity,
TTY, agent PID/start identity, foreground process/group, working directory and
configuration-directory identity. Inspect only fixture processes and selected
fields, never publish full environments or process arguments. Use #1280's
validated identity method and capture format; a title, tab/pane position,
displayed screen, PID alone or inherited environment is insufficient. If the
future implementation uses different record names, document and audit them
before running; today's tmux records are not an iTerm2 encoding contract.

## Lifecycle cases

These are required future outcomes, all currently NOT RUN / NOT IMPLEMENTED
for iTerm2. Run release and window-loss branches with separate fresh native
sessions to avoid concurrent processes on one conversation. Existing core
take-in creates a new thread; do not claim that retaking a released window
reuses its thread. This differs from listing a manually resumed native session
with its existing thread number, which L5c must verify without taking it in.
For L5a, the current hook dispatch/clear exception is in the
[runner](../../internal/runner/runner.go); record the equivalent future path.

| Case and action | Required state and ownership outcome | Required process/file and delivery evidence |
|---|---|---|
| L1: Report an interactive session before take-in | Listed only; no thread/session creation, chat post, event containing session content or ownership routing. Hooks, including permission/question hooks, do not hold or answer requests. | Correlated native/window/process report. Private marker in harmless input absent from reports, database, events, chat and supervisor activity. Preserve DIR baseline. |
| L2: Owner explicitly takes `WINDOW_A` into chosen `SCOPE` | Before acting, notice explains scope permission handling. One thread becomes idle, tied to `NATIVE_A`; external workspace remains non-owned. One relay routes only this agent's hooks. A duplicate take-in with a new request key refuses without a second thread. | Agent PID/start identity, foreground group, TTY, directory and CFG unchanged; no new agent launch. Keep notice, result, thread/record comparison and DIR manifest. Obtain the future window selector from the reviewed implementation; no selector syntax is specified here. |
| L3: One multiline chat input, then a terminal-originated turn | Chat input produces one caller turn and one final chat answer. Terminal input produces one terminal turn, marked as typed at the terminal. State comes from hooks, never screen matching. | Apply the paste/acknowledgement rules below. Exactly one turn end and reply per input, exact native-session attribution; DIR unchanged. |
| L4: Release the idle taken-in thread | `hataori release --root "$fixture_root" "$thread_number"` gives asleep; take-in route and relay go away. Later window hooks only list it; a terminal turn creates no new thread turn/chat post. Release while running or with unacknowledged pending input refuses without ownership mutation. | Same live window, agent PID/start identity, foreground group, dimensions and configuration. No signal to the external agent; DIR manifest, unpushed commit and sentinel unchanged. Keep before/after records and events. |
| L5a: End a separately taken-in fixture session through SessionEnd after a completed turn | Hook alone makes the thread asleep with one `state` event, reason `window closed`; route and relay end. A clear SessionEnd must not count as window closure. | Capture the real ending hook and prove the holder still reports the original agent Running until after asleep/relay exit, using fixture-only synchronization if needed. A test where Alive could cause the transition cannot pass this row. If that ordering cannot be observed, NOT RUN. DIR, commit and sentinel retained; `WINDOW_B` untouched. |
| L5b: Close another taken-in fixture window with no SessionEnd | Definite holder-detected loss makes the thread asleep/window closed once; route and relay end. Unknown liveness alone must leave ownership/state intact. | Operator closes only the verified disposable window, never the app or another window. Prove no ending hook arrived and correlate definite loss with the transition; `WINDOW_B` remains unchanged. No duplicate end/reply; DIR, commit and sentinel retained. |
| L5c: After definite old-agent exit, manually resume its native session in a new fixture window before L6 | New window is listed with the existing thread number; thread stays asleep, no take-in record, input routing, relay or automatic adoption. | Same native ID, different window/process identity and correlated SessionStart/list entry. No concurrent process on that conversation. End only this fixture process/window and prove it gone before L6; retain DIR/CFG and the conversation. |
| L6: Follow up in L5's chat thread | Same native conversation resumes under hataori's own host, in DIR and CFG, using last reported model and the normal hataori launch. No replacement conversation or automatic adoption of another terminal. | Before closing, ask it to remember a unique harmless marker and wait for completion. After resume, require the marker response plus launch evidence of the exact saved native resume ID, directory/configuration and owned host; content recall alone is insufficient. No `session_replaced` event. Manifest/commit/sentinel still match. |
| L7: Close/remove only that fixture thread; exercise the removal pass on a separate closed external fixture | `hataori close` then `hataori remove`, each with explicit root and thread number, remove only hataori records/state. The automatic pass excludes external workspaces before calling a workspace remover; that separate thread stays closed. | Compare DIR manifest, refs, unpushed commit and untracked sentinel before/after both paths. Prove the pass ran after the external fixture exceeded its configured active-age threshold: retain pass/clock evidence and an eligible clean owned positive control removed in the same pass. Observe candidate exclusion/remover non-invocation with fixture instrumentation. A refusal by the normal no-loss checker or an unchanged DIR alone cannot pass. If this is unobservable, NOT RUN. Use the reviewed fixture schedule, not a made-up CLI flag; preserve all external work. |

## Refusal and handover cases

For R1–R4 test both take-in and delivery after a valid take-in, using fresh
fixtures as needed. Snapshot immediately before the attempted operation.
**PASS requires actionable refusal, zero input bytes/keys, no new agent or
thread, and no take-in/ownership mutation caused by the refused operation.**
An error string alone does not pass. Capture the independently observed
terminal input sink, guard result and routing/record diff. Refusal logs/events
may be added; they must not claim delivery or start a turn. Later independently
proven window loss is evaluated under L5, not inferred from a refusal.

| Case | Controlled condition | Binary expected outcome and evidence |
|---|---|---|
| R1: Disabled API | Operator supplies a fixture whose API is already disabled; also test API loss after take-in under separately authorized fixture execution. | Refuse with a message identifying API unavailability and the verified operator remedy. Do not auto-enable it. Zero bytes/keys, no ownership change. Exact setting name/error remains unverified until #1280. |
| R2: Unknown identity | Missing/unrecognized session identity or no provable mapping from reported agent to terminal/foreground group. | Refuse and explain that session/process identity must be re-established. No guessed `ITERM_SESSION_ID` parser, fallback by title or newly launched substitute. |
| R3: Reused/stale identity | Old saved reference and a different live fixture session coexist; include application/session lifecycle reuse if #1280 establishes how to arrange it. | Old reference never targets, adopts, signals or changes the replacement, even when visible labels/positions agree. Preserve old/new identity and coexistence evidence. If reuse cannot be arranged/proved, NOT RUN, not PASS. |
| R4: Changed foreground | After reporting, suspend/exit the fixture agent so a harmless shell or another fixture process owns the foreground; also change it between validation and attempted handover using isolated test instrumentation. | Refuse input and take-in, with a message identifying the changed/unknown foreground process. No shell text or Enter; replacement remains untouched. Record PID/start/TTY/group observations bracketing the attempted write. |

L3 requires a harmless UTF-8 prompt with multiple lines, a leading `-`,
Japanese, quotes and backticks. Freeze its exact bytes/checksum before sending.
Use #1280/#2379 capability evidence for the tested iTerm2/CLI/API versions;
then prove the **integrated holder** delivered one bracketed paste with one
opening and closing mark, unchanged bytes/newlines and only codec-requested
keys. Prompt text must not appear in process command lines. Keep terminal
input-byte evidence distinct from API success, screen rendering and hook
evidence. Require one matching `UserPromptSubmit` for that exact input and
native session, then one turn/end/reply; an API return, screenshot or echo
cannot substitute. Preserve real scrubbed captures under the implementation's
`testdata/` with version/collection metadata, never strings invented from memory.

| Case | Expected classification and response |
|---|---|
| H1: Guard/encoding failure before any write | A `holder.NotSent` result is valid only with evidence that no part was handed over. No Enter after a refused paste. Retry is allowed only under the verified no-write/refusal contract and codec policy. |
| H2: Failure after a prefix or uncertain API acknowledgement | Partial/unknown handover is never `NotSent`. Do not replay the whole paste or send Enter blindly. Capture write boundary/error and codec result (`not delivered` where applicable), retaining the caller's input for diagnosis. Missing hook acknowledgement cannot turn uncertainty into confirmed no-write. |
| H3: All bytes handed over but matching hook missing/altered | Holder handover is distinct from agent acceptance. No delivery PASS; record timeout/mismatch and the actual codec outcome, without automatic duplicate submission or inference from screen output. |

## Negative controls and cleanup

Before relying on capture-backed tests, demonstrate each safety assertion can
fail: in isolated test instrumentation bypass the disabled-API/identity/
foreground guard, misclassify a partial handover as `NotSent`, or alter a
paste byte/drop the matching hook. The corresponding R/H/L3 assertion must
fail; reverting the fix must expose the relevant regression. Run mutations
one at a time on disposable sinks, never sending shell commands to a real
foreground shell. Record baseline, mutation, expected failure, actual result
and restoration revision. Also disable SessionEnd handling while keeping
Alive Running (L5a must fail), remove thread-number association from manual
resume listing (L5c must fail), and bypass automatic external-candidate
exclusion (L7 must fail even when the no-loss checker protects DIR).
A test still green without its fix proves nothing.
No mutations or test execution occur in this documentation cut.

Stop on identity/ownership uncertainty, missing capability prerequisites,
unexpected file changes or ambiguous delivery. Retain evidence and work; do
not repair/reset it to continue. Cleanup only fixture processes whose PID and
start identity were recorded and rechecked. Release an idle external session
before stopping its fixture relay/daemon; hataori must never terminate an
agent it did not start. Operator closure of fixture windows is separate.
Retain DIR (including its only-copy commit), ROOT, CFG and evidence for owner
review; no recursive deletion, app quit, broad process kill or credential
change is prescribed. Record incomplete cleanup explicitly.

## Blank evidence ledger

Copy into the future evidence PR. Keep originals private and publish only
scrubbed artifacts: replace paths, user/channel/session IDs and process values
with consistent labels while preserving equality/difference relationships.
Never publish credentials, configuration contents, full environments or
private prompts. Evidence locations below are bundle-relative sanitized paths.
Use PASS only when every expected observation exists; distinguish FAIL from
NOT RUN (missing prerequisites). No blank row implies success.

| Run fact | Value (blank until execution) |
|---|---|
| Tested commit / source-audit revision / source differences rechecked | |
| hataori / named iTerm2 / real CLI / API client versions; macOS architecture | |
| #403-before-#404 clearance; #1280 capability evidence revision/location | |
| Operator authorization / opu verification / date / fixture labels | |
| Scope/CFG/DIR and thread/session/native/window/process identity mapping labels | |
| DIR manifest, unpushed refs/commit, sentinel and baseline evidence location | |
| Observation deadlines / configured input timeout / actual latencies | |
| Cleanup inventory / retained work/evidence / unresolved conditions | |

| Case | Expected | Actual | Status | Evidence location |
|---|---|---|---|---|
| L1 | Listing only, content/permission isolation | | NOT RUN | |
| L2 | Explicit take-in, one thread/relay, unchanged external agent | | NOT RUN | |
| L3 | Exact multiline paste/ack; one caller and one terminal turn | | NOT RUN | |
| L4 | Idle release, reporting only, unchanged agent/work; unsafe release refused | | NOT RUN | |
| L5a | Hook alone closes while holder still says Running; clear not closure | | NOT RUN | |
| L5b | Definite loss without hook closes once; unknown is not gone | | NOT RUN | |
| L5c | Manual same-native resume listed with existing thread; no adoption | | NOT RUN | |
| L6 | Own-host same-conversation resume in DIR/CFG, no replacement | | NOT RUN | |
| L7 | Explicit removal preserves DIR; proven automatic pass excludes external candidate | | NOT RUN | |
| R1 | Disabled API: actionable refusal, zero write/ownership mutation | | NOT RUN | |
| R2 | Unknown identity: actionable refusal, zero write/ownership mutation | | NOT RUN | |
| R3 | Reused identity: old ref refused, replacement untouched | | NOT RUN | |
| R4 | Changed foreground including handover race: refusal, shell untouched | | NOT RUN | |
| H1 | Confirmed no-write; no orphan Enter | | NOT RUN | |
| H2 | Partial/unknown retained as uncertain; no blind replay/Enter | | NOT RUN | |
| H3 | Missing/altered hook cannot confirm acceptance | | NOT RUN | |
| Negative controls | Each mapped assertion fails without its protection; restored | | NOT RUN | |
| Cleanup | Only verified fixture processes stopped, work retained | | NOT RUN | |

Record documentation review separately: audited main SHA, each source link and
existing command checked, reviewer and review head, and any unresolved gap.
For this Markdown-only PR, run link/source checks, `git diff --check`,
`gofmt -l .` and `GOMAXPROCS=4 go vet ./...`. No Go package is touched, so
no local package test is needed. Documentation-filtered CI skips are recorded
as skips, not executed Linux/macOS tests or live iTerm2 proof. The landing
thread owns merge and the remaining required reviews/gates.
