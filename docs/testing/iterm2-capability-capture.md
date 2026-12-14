# Capture procedure: iTerm2 paste, hooks and foreground identity

This is the documentation-only preparation for #2379, a slice of #1280 and
#404 under #394. It supplies a future experiment and a blank evidence record.
No iTerm2 application, Python API, real CLI or live capture was run for this
document. Every live result below starts as `NOT RUN`.

## Source revision and execution gates

Repository links, existing names and commands were checked against merged
`main` at `7b69699ac2d9e1ff22ab93c0ccf5b91964de9b42`. Before execution, record
the tested commit and recheck differences from that revision in the sources
below. `git rev-parse HEAD`, `hataori version` and `claude --version` identify
the source and installed programs; they are future run steps here.

- [Design section 4.3](../design/overview.md#43-the-session-host-and-terminal-holders)
  defines paste, screen, ownership and liveness requirements;
  [section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started)
  defines hook attribution and the take-in foreground check.
- [Appendix B](../design/overview.md#appendix-b-checks-against-the-real-clis)
  records documentation-only iTerm2 facts read on 2026-11-19. The names
  `Session.async_send_text`, `Session.async_get_screen_contents` and
  `Session.session_id` are historical documentation references, not verified
  capabilities of an installed version. The suggested `ITERM_SESSION_ID`
  shape is third-party information, not an identity parser specification.
- [Appendix E](../design/overview.md#terminal-holders-and-sessions-people-started)
  preserves the full terminal-holder acceptance criteria.
- [Holder contract](../../internal/holder/holder.go): `Input` preserves parts
  and refuses an unencodable input before writing anything; `NotSent` means
  nothing was handed over; an ambiguous error may mean partial delivery.
  `Alive` with `Unknown` never means `Gone`; an unowned window is not stopped.
- [Window hook](../../internal/agent/claudecode/windowhook.go) and
  [window reports](../../internal/window/window.go) currently support tmux
  attribution. They do not establish an iTerm2 report or window-reference
  syntax. No runnable iTerm2 take-in command is specified here.
- [tmux acceptance procedure](tmux-take-in-acceptance.md) supplies the evidence
  format, not macOS commands or live proof for this experiment.

No open prerequisite blocks this document. Actual collection and implementation
remain gated by #403 before #404, as recorded in #394 and #1280. A sibling
preparation document is not a prerequisite. Before a later operator runs this
procedure, the parent owner must confirm that order, authorize the disposable
environment and review the capture harness for the exact installed versions.
This document authorizes no SSH, API enablement, application launch, login,
installation or collection now. It changes no shared configuration or design.

The later harness must name its reviewed revision, input transport, raw
terminal recorder, hook recorder, identity observer and refusal probe. Those
helpers do not exist by virtue of this document. Missing helpers or an absent
iTerm2 holder mean the relevant integration check is `NOT RUN`, never `PASS`.
Do not substitute tmux flags, an invented iTerm2 CLI or synthetic API replies.

## Disposable fixtures and stop conditions

The operator supplies a disposable Mac user environment with an isolated
iTerm2 configuration, application and Python environment, plus an interactive
Claude Code installation using a throwaway `CLAUDE_CONFIG_DIR`. Never copy the
user's configuration, Keychain material, credentials, history or plugins into
it. Prefer a no-login fixture for paste/hook discovery. If a later integrated
step needs authentication, the operator must supply an already authorized
throwaway configuration separately; this procedure performs no login/logout.

Keep a private, operator-owned label mapping outside the repository:

| Label | Run-only fixture |
|---|---|
| `MAC`, `TERM_CFG` | Disposable Mac environment and isolated iTerm2 settings, including separately prepared API-on/API-off states |
| `CFG`, `DIR` | Throwaway Claude configuration and disposable working repository, with a labelled unpushed commit and untracked sentinel file |
| `API`, `HARNESS` | Isolated Python/API package and reviewed capture helpers |
| `PASTE`, `AGENT`, `OTHER` | Separate iTerm2 sessions: raw byte receiver, interactive Claude Code, and an unrelated session for identity comparison |
| `REPLACEMENT` | Harmless foreground job in `AGENT` used only for the I2 mismatch; distinct from the separate `OTHER` session |
| `ROOT`, `SCOPE` | Optional isolated hataori instance and test scope for a later implemented integration; never a production instance |
| `RAW`, `PUBLIC` | Private raw evidence directory and separate scrubbed evidence directory |

Stop and record `FAIL` (observed violation) or `NOT RUN` (missing prerequisite)
if fixture ownership is unclear, a target resolves outside these fixtures,
secrets appear, or a step requires ordinary user settings, production data,
a login, installation or an unapproved API/settings change. Stop after any
unexpected delivery, unexpected identity mismatch or possible work loss; do
not repair or retry the input to make a case pass. For the intentional negative
identity cases I2/I3, first recheck fixture isolation, then continue only to
collect the expected refusal and absence of side effects. API-off is an
operator-prepared state, not permission to change the user's settings.

## Cases and criterion mapping

For **every case**, record the tested commit; exact iTerm2 version and build;
Claude Code CLI version (also for byte-only cases, identifying the paired
CLI run); macOS version/architecture; Python and API package versions; harness
revision; fixture labels; timestamps; expected and actual outcome; and capture
locations. Use a new attempt label for a rerun, keeping the failed attempt.

| Parent criterion in this slice | Cases | Required result and evidence |
|---|---|---|
| #1280 named versions and real captures; #404 unverified input/API facts | V1, P1, H1 | Version manifest, terminal bytes, independent CLI hook comparison |
| #1280 enabled Python API sends one bracketed paste | P1, H1 | One byte-preserving paste and one unchanged submitted prompt; both must pass |
| #1280 disabled API behavior; #404 explicit API-off refusal | D1 | Actual connection/error capture and no input/no take-in effects |
| #1280 session/foreground identity; #404 `ITERM_SESSION_ID` attribution | I1, I2, I3 | Positive attribution, stale foreground rejection, unknown identity rejection |
| #1280 remaining unknowns and eventual Appendix B update | S1, all cases | Capability inventory and evidence-backed conclusions, including unknowns |
| #404/#394 broader take-in, release and window-loss acceptance | Future gate only | Full parent integration remains separate; these capability cases do not complete it |

### V1. Manifest and isolation baseline

Action: record versions from the installed application/version metadata,
`claude --version`, `hataori version` if used, and `git rev-parse HEAD` in the
source checkout. Record the Python/API package versions using that fixture's
own metadata, without dumping its environment. Review the harness and take
before-state inventories/checksums of fixture settings, `DIR` work and optional
`ROOT` thread/take-in records. Capture: `V1-manifest` and `V1-baseline`.

Expected: all fixtures and exact versions are identifiable; no user settings
or credentials were imported. Missing version or fixture provenance blocks
later cases. No claim of successful paste or identity follows from this case.

### P1. Enabled API, terminal paste bytes

Action: in `PASTE`, use the reviewed raw receiver that explicitly enables
bracketed paste and records received bytes without terminal echo or newline
translation. Through the fixture's enabled Python API, target that exact
session and send one text part using the candidate `Session.async_send_text`
path. Supply the bracketed-paste opening marker, the UTF-8 prompt below and
the closing marker as one candidate paste; log the API call boundaries and
actual completion/error. Do not use `async_inject`, which the historical
notes describe as program output, as evidence of terminal input.

Use this synthetic **input**, never as fabricated captured output:

```text
- capture-only alpha
日本語 "double" 'single' `literal`
last line
```

The fixture file contains LF between lines and no final LF. Preserve its byte
length and digest. Expected bytes are exactly `ESC [200~`, those UTF-8 bytes,
then `ESC [201~`, once, with no LF-to-CR conversion, extra markers or implicit
Enter. A later explicit submit key is a separate action, outside this capture.
Capture: `P1-api-call` and `P1-terminal.bin` with a hex view and comparison.

Expected success: the raw receiver confirms one bracketed paste, byte for byte.
An API success return or screenshot alone proves nothing about bytes. If marks
are stripped/duplicated, lines execute separately or recording cannot prove
semantics, record failure/unknown and keep the holder non-shipping. Do not
fall back to sending lines as keystrokes or resend after ambiguous delivery.

### H1. Same path, real Claude Code and UserPromptSubmit

Action: in the separately labelled `AGENT` session, start the real interactive
CLI with `CFG` and a reviewed fixture-only hook recorder. Record readiness and
bracketed-paste mode evidence independently of prompt delivery. Send the same
P1 fixture through the same API path once; record any explicit submit key and
its timing separately. Capture the real `UserPromptSubmit` JSON privately.
Capture: `H1-api-call`, `H1-mode`, `H1-hook.json`, `H1-prompt.bin` and comparison.

Expected success: one submitted prompt and one `UserPromptSubmit` for the
attempt; decode the JSON `prompt` string and compare its UTF-8 bytes with the
input fixture, with no trimming, newline conversion or Unicode normalization.
Compare decoded prompt bytes, not JSON escape spelling. Keep event count and
attempt correlation evidence; a rendered screen is not hook evidence. Missing,
changed or duplicate submission fails; uncertain mode/delivery stays unproved
and blocks shipping. P1 cannot stand in for H1, nor H1 for P1.

### D1. Disabled API refuses without effects

Action: use the operator-prepared API-off configuration, with a fresh labelled
session and the same harness request. Save the actual API connection failure,
exception or timeout, including elapsed time and exit status where available.
Do not prescribe a made-up error string. If a future holder is available,
exercise its take-in/input refusal as well, recording actual diagnostics and
before/after fixture thread, report and take-in state. Capture: `D1-api-error`,
`D1-no-input` and, when implemented, `D1-refusal-state`.

Expected: no terminal input, Enter, new thread or take-in record; the future
holder's refusal explains that the Python API is unavailable/disabled. An API
failure alone does not prove a holder diagnostic: leave that part `NOT RUN`
until implemented. Never enable the API as automatic recovery. An ambiguous
failure after a possible write is not evidence of `NotSent` and is not retried.

### I1. Positive session and foreground attribution

Action: observe only `ITERM_SESSION_ID` from the `AGENT` hook environment,
the API session identifier and the session's terminal/root process metadata.
Independently observe the hook's agent ancestor, terminal device, process
identity and foreground process group using the reviewed macOS observer.
Correlate these at the same time with `AGENT`, and compare with `OTHER` so a
matching label/title cannot satisfy the check. Capture: `I1-hook-env`,
`I1-api-identity`, `I1-process` and the labelled join/comparison.

Expected: the reported interactive Claude process demonstrably belongs to
that API session's terminal and foreground group; only it passes the future
take-in check. Discover the real variable shape and mapping rather than
assuming a UUID suffix is sufficient. No current iTerm2 report schema is
implied. If the mapping, interactivity or foreground owner cannot be proved,
refuse; an inherited environment variable, process name or API root PID alone
is insufficient. Record capability discovery and implemented take-in checks
separately if only the former is available.

### I2. Foreground process no longer matches the report

Action: retain the genuine I1 report, then suspend/end the fixture agent or
replace the foreground job with `REPLACEMENT` in the same fixture session.
Observe the new foreground group without refreshing the report to hide
staleness.
Probe the later holder's take-in and input check using the stale reported
agent, with harmless receiver instrumentation, not executable shell text.
Capture: `I2-before`, `I2-after`, `I2-refusal` and `I2-no-effects`.

Expected refusal: no take-in/thread mutation, paste or trailing Enter reaches
the replacement process. Matching session environment with a different
foreground process must fail. Record separately whether atomic validation
at delivery is available: a preflight lookup alone cannot prove that property.
Without an implemented safe probe this integration result is `NOT RUN`;
unknown identity or a race the transport cannot exclude cannot be reported
as safe delivery. Do not kill, signal or resume any process outside fixtures.

### I3. Unknown identity, disappearance and reuse

Action: with separately labelled sessions, omit the fixture's identity value,
try an unresolvable/stale value, and close/recreate only the disposable target.
Record actual API lookup and process observations, including whether a new
session could reuse an old reference. Use distinct sub-attempt labels.
Capture: `I3-missing`, `I3-stale`, `I3-recreated`, and refusal/no-effects records
from the future holder when available.

Expected refusal: unknown/ambiguous identity never selects the current window
or another session, never sends input and never establishes a take-in. An
unavailable API or failed lookup is `Unknown`, not proof the agent is `Gone`.
If reuse cannot be excluded, identity remains unsupported and non-shipping.
Do not invent identifiers and present them as captured API output.

### S1. Screen and remaining capability inventory

Action: in a labelled fixture, capture the actual result of the candidate
`Session.async_get_screen_contents` path alongside a known fixture display
change. Capture: `S1-screen` and `S1-capabilities`. Record whether this proves
only a snapshot; it supplies no proof of raw output from the first byte.
Inventory start, stop, liveness and reference lifetime against section 4.3,
linking evidence or explicitly marking each unknown/unrun.

Expected: snapshots are not raw output and never determine agent state. No
start capability is claimed without the raw-output requirement and separate
proof; no unowned session is stopped. Unknown capabilities remain unsupported.
The later #1280 evidence PR updates Appendix B with only observed versions,
results and remaining unknowns. This document does not update it, choose a
capability policy or satisfy the full #404 take-in/window-closing criteria.

## Evidence retention, stop and cleanup

Keep paste evidence (`P1-*`), hook evidence (`H1-*`) and session/process identity
(`I1-*` through `I3-*`) as separate files with a common attempt manifest.
Retain real captures privately first. The later evidence owner places reviewed,
scrubbed fixtures under an appropriate labelled `testdata/` directory, with a
README giving versions, tested commit, harness revision, capture steps and
redactions. This preparation adds no captures or fixture directory.

Scrub a copy, never the only raw evidence. Replace private session IDs, PIDs,
terminal identifiers, paths and account names consistently with labels,
preserving identity equalities and mismatches in a mapping description. Never
publish environment dumps, app preference exports, login links, credentials,
hostnames or local absolute paths. Keep the synthetic paste and decoded prompt
bytes unchanged for the byte comparison; if they contain unexpected sensitive
content, withhold them and rerun later using clean fixtures. Review logs, JSON,
metadata and screenshots by hand before publication; record every redaction.

On stop, preserve the failed attempt and all fixture work before cleanup.
Stop only the harness/receiver/CLI processes recorded as created by this run,
after rechecking their identity; close only the labelled disposable sessions.
Never stop all iTerm2 processes or use a broad process-name kill. Stop an
optional fixture daemon only by its recorded process, with its isolated root.
Leave ordinary applications, settings, logins and production services alone.
The operator decides when to discard `CFG`, `TERM_CFG`, `ROOT` and `DIR` after
checking unpushed commits, untracked files, stashes and nested repositories;
uncertain ownership or unsaved work means retain them. Save scrubbed evidence
and its manifest before discarding any temporary recordings. No blanket
recursive deletion or resetting a working directory is part of this procedure.

## Blank evidence record

Copy into the later evidence PR. Fill the run manifest and every case row;
`Versions` refers to the complete version set above, never just "latest".
Use `PASS`, `FAIL` or `NOT RUN`. Missing helper/integration support stays
`NOT RUN`; an observed mismatch is `FAIL`. A refusal case passes only when
both refusal and absence of side effects are evidenced. None of these rows
completes #1280/#404, waives independent/provider reviews, the
[merge gate](../testing.md#the-merge-gate), protocol rules or actual-main gates.

| Run manifest field | Value |
|---|---|
| Tested commit and source differences rechecked | |
| iTerm2 exact version/build; CLI exact version | |
| macOS version/architecture; Python/API package versions | |
| Harness revision and reviewed capture/observer/probe methods | |
| Fixture labels; private mapping custodian | |
| API-on/off configuration labels and baseline checksums | |
| #403-before-#404 gate confirmation; operator authorization | |
| Date; attempt label; operator; scrubbing review | |

| Case / capture | Tested commit | Versions | Fixture labels | Expected result | Actual result | Evidence location | Status |
|---|---|---|---|---|---|---|---|
| V1 manifest/baseline | | | | Exact versions and isolation established | | | NOT RUN |
| P1 API/terminal bytes | | | | One unchanged bracketed paste | | | NOT RUN |
| H1 hook/prompt comparison | | | | One unchanged UserPromptSubmit | | | NOT RUN |
| D1 API-off discovery | | | | API unavailable; no input | | | NOT RUN |
| D1 holder refusal | | | | Explicit API refusal; no state/input effects | | | NOT RUN |
| I1 attribution discovery | | | | Session, terminal and foreground agent joined | | | NOT RUN |
| I1 take-in check | | | | Only reported interactive foreground agent passes | | | NOT RUN |
| I2 stale foreground | | | | Take-in/input refused; no paste/Enter/state change | | | NOT RUN |
| I3 missing identity | | | | Refused; no effects | | | NOT RUN |
| I3 stale identity | | | | Refused; no effects | | | NOT RUN |
| I3 recreated session | | | | Old reference never targets new session | | | NOT RUN |
| S1 screen/capability inventory | | | | Snapshot/raw distinction; explicit remaining unknowns | | | NOT RUN |
| Cleanup and scrub review | | | | Evidence retained; only owned fixtures stopped; work preserved | | | NOT RUN |
