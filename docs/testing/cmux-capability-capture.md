# Capture procedure: cmux capabilities on macOS

This is the preparation and blank evidence record for #2378, a documentation-only
cut of #1278 under #403 and #394. No cmux application, Mac connection, terminal,
provider or capture was operated to write this procedure. All live results are
`NOT RUN`. This document does not complete a parent, enable a holder, update
Appendix B's observed results or decide which program answers permissions.

## Sources and established boundaries

Repository references and existing names were checked against merged `main` at
`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`:

- [Section 4.3](../design/overview.md#43-the-session-host-and-terminal-holders)
  specifies unchanged input bytes, hook acknowledgement, foreground/identity
  safety, and first-byte raw output as a prerequisite for starting sessions.
- [Section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started)
  requires explicit take-in and refusal when foreground or terminal identity
  cannot be established. Hook reports identify the window; screens do not
  establish state. A person's window is released, never stopped by the holder.
- [Appendix B](../design/overview.md#appendix-b-checks-against-the-real-clis),
  “Documentation read on 2026-11-19”, records cmux **documentation only** for
  v0.65.2.2. These are unverified claims, not the version tested by this procedure.
- [Appendix E](../design/overview.md#terminal-holders-and-sessions-people-started)
  keeps real cmux capture, the take-in criteria and exactly one permission
  answerer as shipping gates.
- [Holder contract](../../internal/holder/holder.go),
  [window reports](../../internal/window/window.go), and the
  [tmux take-in procedure](tmux-take-in-acceptance.md) establish the repository
  boundaries and evidence conventions. tmux's reference format, commands,
  transport and successful tests are not cmux evidence.
- [Section 3.4](../design/overview.md#34-decision),
  [the captured tab test](../../internal/agent/claudecode/tabs_test.go) and
  [the real tmux probe](../../internal/holder/tmux/real_test.go) distinguish
  terminal delivery from CLI normalization: Claude Code 2.1.328 reports pasted
  tabs as four spaces. P1 tests raw bytes; P2 uses a separate CLI prompt.

The cmux names below are an inventory from that merged Appendix B, not runnable
instructions or verified support: `paste`, `send`, `send-key`, `read-screen`,
`capture-pane`, `pipe-pane`, `events`, `surface-health`, `new-workspace`,
`new-surface`, `close-surface`, `--command`, `--force`, `CMUX_SURFACE_ID`,
`CMUX_SOCKET_PATH`, `CMUX_WORKSPACE_ID`, and `claude-hook install`. The appendix
describes refusal for `send`/`paste`; do not assume the same guard for a named key.
Never use `--force` or `claude-hook install` in this run. The latter is documented
as writing user settings outside a cmux shell.

No cmux take-in invocation or holder configuration is supplied here. The design's
future cmux path must not be inferred from the existing tmux CLI syntax. Before
execution, the operator checks the tested revision against this source revision,
records changed source names, and captures the installed cmux version's actual
help/API contract. Missing or different interfaces remain unknown and refuse;
do not guess flags or substitute tmux operations.

## Execution gates (parent task only)

Writing/reviewing this document needs no open prerequisite or live environment.
Executing it remains #1278/#403 work, with these gates supplied by its operator:

1. Record the parent execution order from #394: holder operations around today's
   host; plugin and tmux take-in, including #400 and #401; tmux starts; macOS
   holders last, with hataori running on macOS. #1278 explicitly waits for
   #400/#401 merged. Check actual merged evidence, not the parent's unchecked
   boxes. This child neither bypasses the order nor waits on sibling preparation.
2. Supply a disposable Mac and cmux application authorized for the experiment,
   with no real-user sessions, configuration or work. No worker connects to a
   Mac or operates an application as part of this documentation child.
3. Supply a throwaway `CLAUDE_CONFIG_DIR`, isolated cmux settings, scratch
   repository, output directory and versioned observation fixtures. Hooks can
   run without login; do not authenticate, copy credentials, change a real
   account or assume model/tool calls work without an operator-supplied fixture.
   Any permission probe needing provider access is a separate operator gate.
4. Approve the bounded fixture commands and confirm observation hooks do not
   answer permissions or change hook precedence. If a live case needs missing
   parent integration, leave it `NOT RUN` with that gate; do not implement a
   holder to make this capture preparation executable.
5. Before holder implementation, the parent must record real captures and
   resolve the permission-answerer design decision. Before shipping, it must
   also satisfy its existing provider/independent/authority/privacy reviews,
   protocol rules, merge gate and actual-main acceptance. This document waives
   none of them.

Use labels `MAC`, `APP`, `CFG`, `DIR`, `OUT`, `SURFACE-A`, `SURFACE-B`, `SOCKET`,
`WORKSPACE`, `AGENT-A`, `AGENT-B` and `OBSERVER`. Keep their private mapping outside
the repository. `DIR` is a new disposable repository with a labelled sentinel
commit and untracked sentinel file; preserve both through stop/cleanup checks.
Record each fixture's purpose, source revision/digest, ownership and permitted
effects before starting. An instrumentation fixture is future operator-supplied
code, not a capture fabricated for this document.

## Capture method and stop rules

Keep original captures privately. Publish only reviewed scrubbed copies under
an operator-chosen `testdata/` directory in the parent's evidence PR. No capture
files are added by this child. Use the case IDs below as filename prefixes.
Every capture has a metadata sidecar containing the run/case ID, tested commit,
OS/architecture, application and CLI versions, observer revision, fixture labels,
exact action/arguments (scrubbed), relevant integration settings, timestamps and
ordering, exit status, byte counts/digests, expected/actual result, and status.
Record unavailable fields explicitly; never replace an unknown with a guess.

Capture stdout and stderr separately, with exit status and a timeline correlating
the application operation, terminal receipt, hook event and any reply. Capture
only allowlisted environment fields and fixture processes, not a whole process
environment or user settings dump. A screen image supplements these records;
it never proves byte preservation, foreground identity, hook acknowledgement or
first-byte output.

Stop the affected case if ownership is uncertain, a prerequisite is missing, an
operation reaches beyond the disposable fixtures, authentication is requested,
or an observation could lose work. Unexpected behavior is `FAIL`; an action not
performed is `NOT RUN` with its gate. Unsupported/unknown capability is a
refusal to use that capability, never a successful take-in/start. A successful
negative case means the unsafe operation was refused without effects.

On a refused or uncertain paste, send no subsequent Enter, forced retry or blind
replay. Preserve the partial prompt/dialog and capture what happened. When the
program/terminal/surface cannot be identified, perform no delivery or signalling.

## Case matrix

Expected observations below are acceptance targets, all **unverified for cmux**.
Start with V1. Qualify the receiver/paste/key paths with P1, P3 and K1 before
P2's real CLI submission. Then collect paste refusals, identity, permission
observation and output. K1 uses independent guarded fixtures, not the prompts
left by F1–F3. Use fresh labelled fixtures when a case changes identity or
settings; do not reuse stale references for a later positive case.

| ID | Action | Expected observation / refusal boundary | Required capture |
|---|---|---|---|
| V1 | Record the tested commit, OS, installed app and CLI versions; capture their actual help/API surface and active integration mode. | Each operation used below has a version-specific, operator-reviewed interface. Unknown operations stop their cases. | `V1-versions`, `V1-contract`, fixture manifest and source comparison. |
| P1 | At a disposable byte-recording terminal receiver with bracketed paste enabled, paste a fixture containing several lines, a leading `-`, Japanese, quotes, backticks, tab and trailing newline. Keep source bytes off process arguments. | Exactly one bracketed paste; payload bytes unchanged, including LF versus CR and UTF-8. Record framing separately. If the interface cannot avoid exposing text in arguments, refuse that input path. | `P1-source` bytes/digest, `P1-terminal` raw bytes, operation result and byte comparison. |
| P2 | Paste a separate benign multiline CLI fixture with a leading `-`, Japanese, quotes and backticks, but no tab, CR or trailing newline, into the idle interactive CLI. Submit once only after complete paste handover and the key's eligibility are established. Observe its real `UserPromptSubmit` hook. | One prompt whose decoded hook text matches the CLI fixture, and one matching acknowledgement. Compare the JSON field after decoding, not JSON escaping. A successful cmux command or matching screen alone is not delivery. Missing/mismatched acknowledgement leaves delivery unconfirmed; classify observed CLI normalization separately from terminal byte loss. | `P2-source`, `P2-operation`, `P2-hook` real payload, correlation timeline and decoded-prompt comparison; screenshot as context only. |
| P3 | With the byte receiver, separately probe terminal bracketed-paste disabled and a labelled unsafe-control-byte fixture; with a fresh idle receiver observe one benign named key. | Record actual framing, transformations and key bytes. A path that splits multiline input, replaces control bytes or cannot encode a requested key cannot claim unchanged input support; unsupported input is refused. No control-byte probe goes to a shell or real agent. | `P3-source`, `P3-terminal`, mode/key inventory and per-subcase comparison/results. |
| F1 | Open a disposable CLI question dialog and attempt the P2 paste without forcing. | Refusal, no bytes handed over, dialog unchanged, no submitted prompt/hook acknowledgement. Do not send a key after refusal. | `F1-operation` stdout/stderr/status, before/after dialog and terminal/hook observations. |
| F2 | Repeat F1 with a permission dialog. | The same refusal, no answer generated by this paste and no Enter/forced retry. Record competing responders separately in Q1. | `F2-operation`, before/after dialog, hook/answer timeline and terminal observations. |
| F3 | Type part of a prompt manually, then attempt a paste without forcing. | Refusal with the original partial prompt intact; no merged/submitted prompt, hook acknowledgement or retry. | `F3-operation`, partial-prompt byte record and before/after screen/hook observations. |
| K1 | On separately initialized disposable question-dialog, permission-dialog and partial-prompt fixtures, probe `send-key` without forcing, using only a key independently established as non-submitting and non-answering in each context. Never follow an F1–F3 refusal with this probe. | Determine whether named keys share the guard claimed in section 4.3. Refusal must leave each fixture unchanged. Appendix B does not establish this behavior. If no safe probe or authoritative eligibility check exists, leave the case `NOT RUN` and key-guard support unknown; do not qualify the input path for shipping. | `K1-contract`, per-context operation results, before/after terminal/dialog and hook records, safe-key basis or explicit gate. |
| I1 | From a fixture CLI hook, record the labelled `CMUX_SURFACE_ID` and `CMUX_SOCKET_PATH`; independently correlate the surface's terminal and foreground process with `AGENT-A`. | One live terminal/foreground agent matches the hook reporter. Environment inheritance alone does not prove identity. Record which application/OS observations establish the match. | `I1-hook-identity`, surface inventory and fixture PID/parent/process-group/terminal/start-identity observations. |
| I2 | Suspend or end `AGENT-A` in a fresh fixture so a shell/other process is foreground; include a background/noninteractive child inheriting the same cmux environment. | Neither inherited IDs nor an old hook makes the process eligible for take-in/input. No delivery to the shell. Missing foreground evidence refuses. | `I2-before-after`, inherited-field subset, foreground observations and refusal record; pending holder checks stay gated. |
| I3 | Close only `SURFACE-A`, recreate a fixture surface, and separately restore/restart the disposable app using its supported mechanism. Compare surface, socket, workspace and process identities before/after. | Record changed and reused IDs; Appendix B's reuse-on-restore claim is unverified. An old reference must never authorize another surface/process. Surface loss/health must be established from records, not screen text; ambiguous health is unknown, not gone. | `I3-lifecycle`, close/health results, before/after inventories, restore timeline and stale-reference refusal evidence or explicit missing integration gate. |
| Q1 | Observe the permission paths as described below, each on fresh fixtures. | Identify every potential and actual responder. No design choice is made here; duplicated or unobservable answers block parent implementation. | `Q1-hook-inventory`, per-mode request/response captures, responder ledger and unresolved decision. |
| R1 | Before starting a disposable byte-emitting fixture, establish the candidate output subscription; emit a known first-byte marker, escape/bracketed-paste-mode bytes, then numbered chunks. Compare receiver bytes/positions to the source. | Prove raw bytes from byte zero, not just output after subscription/first screen. If only snapshots or decoded text are available, raw/start support remains unsupported or unknown. | `R1-source`, output stream bytes/offsets, setup/start timeline and byte comparison. |
| R2 | In that fixture, generate enough output to exercise trimming; disconnect/reconnect the observer and record positions and any gaps. Inspect candidate `pipe-pane`/`events` output separately from screen snapshots. | Positions retain their meaning across trimming; missing prefix, lost bytes, rendered text or unrelated event JSON does not establish raw output support. Never infer tmux semantics from a shared command name. | `R2-stream`, reconnect/trim timeline, offset/gap comparison, `read-screen`/`capture-pane` snapshot samples and transport classification. |
| C1 | Save evidence, then stop and clean up only labelled fixtures using the procedure below. | No unowned process/window is stopped; sentinel commit/file retained; no real-user settings changed. | `C1-before-after`, cleanup ledger and retained-evidence inventory. |

For P3, K1, I2, I3 and R2, give each variant its own actual result, status and capture
suffix in the copied record; a combined `PASS` requires every variant to pass.
Do not construct a fake “real CLI” payload or byte capture from these examples.

## Observe permissions without deciding the answerer

The parent question is which program answers a taken-in permission request:
cmux's wrapper/hooks or hataori's hooks/relay. Keep the answer **pending** here.
Use observation-only recording that preserves the actual handler order and
responses. Never approve a tool by typing into an unrelated permission dialog.

1. Inventory the disposable CLI's effective hook sources and order: cmux wrapper
   injection, fixture user/project settings, hataori plugin/relay and CLI normal
   permission flow. Label each handler and executable revision; record possible
   responders even if no reply was observed. Do not infer precedence from docs.
2. With an operator-approved harmless fixture permission request, observe the
   cmux-only baseline, the hataori-only path if the parent fixture supports it,
   and both present. Also distinguish listed/not-taken-in from taken-in. The
   latter modes stay `NOT RUN` while cmux take-in integration is unavailable;
   do not pretend a tmux run proves them or write holder code before the decision.
3. Correlate one request by a scrubbed stable label through each hook's input,
   stdout/stderr/exit/timeout, relay response, cmux feed and CLI continuation.
   Record native CLI/manual answers too. Hook execution or a UI notification is
   not proof that the hook answered. A silent exit is an observation to record,
   not permission to assume another responder won.
4. Record count, timing, value and program for each attempted and accepted
   answer, including late/duplicate/conflicting answers and indeterminate
   attribution. No request, no visibility or an unavailable path is `NOT RUN`
   or unknown, never evidence of exactly one answerer.

| Mode / request label | Configured competing responders | Observed attempted answers (program/value/order) | Accepted answer and continuation evidence | Count / unknowns | Status |
|---|---|---|---|---|---|
| cmux-only | | | | | NOT RUN |
| hataori-only, parent fixture gate | | | | | NOT RUN |
| both, listed/not taken in | | | | | NOT RUN |
| both, taken in, parent fixture gate | | | | | NOT RUN |

The parent's maintainer records the evidence-based exactly-one-answerer decision
and required follow-up before implementation, then proves that chosen path in
the real integrated test before shipping. This document makes no selection.

## Stop and cleanup

1. On failure, halt new input and preserve evidence first. Cancel only the
   observer/fixture operations whose ownership and current identity are proven;
   never kill by a reused PID or stale surface ID.
2. Stop `OBSERVER` and byte-emitter/receiver processes started for this run by
   their recorded identities. End the disposable CLI through its fixture-owned
   terminal only when no work needs saving. Release any future taken-in fixture
   through the parent's reviewed procedure; a holder must not kill a person's
   window. Do not use global app quit, all-surface close or broad process kills.
3. Close only current labelled disposable surfaces, after rechecking identity.
   If an identity is uncertain, leave it for the operator instead of guessing.
4. Compare the sentinel commit, untracked-file digest and fixture settings to
   their before records. Preserve unexpected changes; do not reset or overwrite
   them to make cleanup appear successful. Save the fixture settings delta and
   retain the data until the operator confirms it is disposable and unneeded.
5. Publish only scrubbed evidence. Discarding `CFG`, `DIR`, app fixture settings
   or `OUT` is the operator's separate action after preservation checks. Never
   log out an account, touch a real configuration, deploy or restart a service.

## Scrubbing checklist

- Replace hostnames, usernames, private IDs, socket paths, local absolute paths,
  session/request IDs, repository remotes and process identifiers with consistent
  fixture labels. Preserve identity equalities, differences, ordering and reuse.
- Remove credentials, authorization headers, tokens, sign-in URLs/codes, personal
  prompts/tool inputs, settings unrelated to the fixture and identifying screen
  chrome. Review stderr, metadata and image/video frames as well as stdout.
- Use synthetic public fixture text at collection time for byte comparisons.
  Preserve LF/CR, UTF-8, control bytes, framing and offsets; keep real original
  hashes privately. If scrubbing changes bytes/positions, label that fact and
  retain a nonsecret comparison artifact; do not claim a scrubbed digest is the
  original digest. Never invent replacement terminal/API output.
- Inspect every published file and sidecar manually. Do not publish an artifact
  that cannot be scrubbed while retaining the relevant proof. Record that gap.

## Blank evidence record

Copy these tables into the parent's evidence PR. Fields stay blank until the
operator's actual run. Use only `PASS`, `FAIL` or `NOT RUN`; absence of evidence
cannot become `PASS`. Each case row references the run metadata plus its own
sidecar so commit, versions and fixtures remain attributable per case.

| Run metadata | Value |
|---|---|
| Run label / date / operator label | |
| Tested commit / differences from source revision rechecked | |
| macOS version / architecture | |
| cmux app version / build / CLI version / contract revision | |
| Claude Code version / hataori version (if used) | |
| Observer and fixture source revisions / digests | |
| Disposable fixture labels and integration/hook modes | |
| Parent execution gates satisfied / remaining gates | |
| Private original evidence retained / scrubbed evidence location | |
| Permission-answerer design decision | Pending; belongs to #1278/#403 |

| Case | Tested commit / version sidecar | Fixture labels | Expected result | Actual result / gate | Evidence location | Status |
|---|---|---|---|---|---|---|
| V1 | | | Named versions and reviewed interfaces | | | NOT RUN |
| P1 | | | One paste with unchanged payload bytes | | | NOT RUN |
| P2 | | | Matching real CLI hook acknowledgement | | | NOT RUN |
| P3 | | | Modes/control bytes/key classified; unsafe paths refused | | | NOT RUN |
| F1 | | | Question dialog paste refused, no effects | | | NOT RUN |
| F2 | | | Permission dialog paste refused, no effects | | | NOT RUN |
| F3 | | | Partial prompt paste refused, original intact | | | NOT RUN |
| K1 | | | Named-key guards independently established or explicitly gated | | | NOT RUN |
| I1 | | | Hook reporter matches live surface terminal/foreground | | | NOT RUN |
| I2 | | | Inherited/stale process identity refused | | | NOT RUN |
| I3 | | | Changed/reused surface distinguished; stale reference refused | | | NOT RUN |
| Q1 | | | Competing/actual permission responders attributed; decision pending | | | NOT RUN |
| R1 | | | Raw stream from first byte or explicit unsupported/unknown | | | NOT RUN |
| R2 | | | Trimming/reconnect offsets and snapshot distinction established | | | NOT RUN |
| C1 | | | Fixture-only cleanup, work preserved | | | NOT RUN |

## Criterion mapping and documentation review

| Parent criterion in this slice | Actions and expected observations | Required evidence |
|---|---|---|
| #1278 named-version multiline paste/hooks/foreground captures | V1, P1–P3, F1–F3, I1–I3 | Versioned real captures and comparisons, scrubbed under `testdata/` by the parent |
| #1278 first-byte output and permission-answerer resolution | R1–R2; Q1 observation, then separate parent decision | Raw/snapshot classification, responder ledger, later design decision and integrated proof |
| #1278 Appendix B actual results with explicit unknowns, no user secrets | All case sidecars, scrubbing and blank record | Parent's later evidence-based Appendix B update; none made by this child |
| #403 unverified section 4.3 claims, identity and input refusal | V1, P1–P3, F1–F3, K1, I1–I3, Q1, R1–R2 | Real operation/byte/hook/identity records, including unsupported cases |
| #403 and Appendix E take-in/closing integration | I2–I3 identify capability prerequisites only | Later parent integration acceptance remains required; this procedure is not its proof |

Documentation review checks all relative links and named commands/flags against
the source revision above, and verifies the single-file diff. cmux names are
checked as documentation claims only; actual syntax/support is a V1 run gate.
The reviewer confirms that every live row starts `NOT RUN`, no captures or
executed-run claims were fabricated, and established repository contracts,
unverified application behavior and future operator gates remain distinct.
