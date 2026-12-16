# Directory-hook trust acceptance preparation

This is the procedure and blank evidence record for [#855](https://github.com/yousan/hataori/issues/855), prepared by [#2450](https://github.com/yousan/hataori/issues/2450).
It supplies no execution evidence and enables no feature. All cases below are
**NOT RUN**. Source inspection used merged revision
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`; record a new tested revision for
any later execution and recheck the source and ownership then.

## Parent implementation update (#855)

The implementation accompanying #855 connects `directoryTrustPolicy` to the
codec for the captured skills/agents dialogs and adds real 2.1.348 command
and home-folder observations (see the capture README). All trust subsets are
replayed by `TestDirectoryHooksExactTrust` and `TestDirectoryHooksCommands`;
`TestHomeTrustDialogNeverAnswered` covers the captured home variants.
`TestDirectoryHooksWaitForCursorRedraw` uses a declared derived redraw for
Enter. Unknown screens still get no key. Exact codec-policy comparisons use the values
passed in `Spec.TrustFiles`; the configuration loader retains its existing
outer-whitespace normalization. Historical recordings and the
source-pinned preparation below remain unchanged; they are not a current
runtime result. The old refusal-only expectations below describe that pinned
revision, not #855's trusted-answer behavior. No live trusted-answer or
actual-main result is claimed by this preparation record.

## Contract and implementation boundary

The [December 12 owner decision](https://github.com/yousan/hataori/issues/855#issuecomment-7651261350)
permits each of `.claude/skills`, `.claude/agents` and `.claude/commands` as
one `trust_files` entry. Answer "Yes, I trust this folder" only when every
named directory and settings file is listed. Otherwise send no key and fail
the start at once, explaining that hooks are the reason and naming every
untrusted declaration. The home-folder variant is never answered and must
fail at once naming it. Any other directory or text gets no key.

The [design, section 3.5](../design/overview.md#35-what-hooks-do-not-cover-and-other-risks)
describes the existing captured folder-trust startup path. Keep three distinct
observations:

- **Historical collection:** the four #2225 recordings received no key and no
  event within 15 seconds, before recognition was implemented. Empty recorded
  `events.txt` files are historical facts, not today's replay expectation.
- **Merged immediate refusal (#2284):** [directory_hooks_test.go](../../internal/agent/claudecode/directory_hooks_test.go)
  replays those four recordings. [screen.go](../../internal/agent/claudecode/screen.go)
  recognizes only skills/agents, alone or with `.claude/settings.json`, and
  immediately emits one `SessionEnded` / `BlockedAtStart` with no keys and
  empty `Trust`. It does this even with all entries trusted, confinement or
  `NoProjectSettings`. Its reason names **all declared hooks sources**, not
  a computed subset of untrusted entries.
- **Merged pure policy (#2316), future runtime integration:**
  [directory_trust_policy.go](../../internal/agent/claudecode/directory_trust_policy.go)
  returns eligibility and untrusted declarations in input order. It has no
  runtime caller and sends no keys. Trusted answering, further capture-backed
  recognition and immediate home refusal remain parent work. Eligibility alone
  proves neither screen recognition nor startup behavior.

[PR #2308](https://github.com/yousan/hataori/pull/2308) retains shared
parser/codec ownership and its separate MCP approval decision. This document
changes no parser, key path, capture, configuration reference, MCP policy or
shared design. It has no open implementation prerequisite of its own.

## Decision table

Here `D` is any of the three exact directories above, `S` is any subset of
`.claude/settings.json` and `.claude/settings.local.json`, and `T` is the
literal `trust_files` list. For a complete recognized ordinary dialog, check
**every declaration**, including all named settings files, rather than only
the directory or only the `Trusting this folder loads` line.

| Case | Declarations and trust input | Pure policy result today | Required parent runtime result (future unless stated) |
|---|---|---|---|
| P1 | Each `D`, alone; `T` contains exactly `D` | eligible; no untrusted declarations | Answer Yes only after full recognition and settling; current runtime still refuses the captured skills/agents cases |
| P2 | Each `D` with each `S` (none, either file, both); every entry in `T` | eligible; no untrusted declarations | Answer Yes after recognition; commands and local-settings combinations lack directory-hook captures |
| P3 | All three directories and both settings files, all in `T` | eligible; no untrusted declarations | Answer Yes only when the whole dialog is recognized; combined capture missing |
| P4 | Any nonempty subset of P1–P3's entries missing from `T` | ineligible; exactly the missing declarations, in declaration order | **No key**; immediate `BlockedAtStart`, reason says hooks and names each missing entry |
| P5 | Only a prefix, descendant, case or path variant is trusted, or appears as a declaration (even if itself listed) | ineligible; variant or unmatched declaration is untrusted | **No key**; unknown screen stays unanswered; recognized missing-trust case fails at once |
| U1 | Unknown directory such as `.claude/plugins` or `.claude/foobar`, even if listed | ineligible; unknown declaration returned | **No key**; unknown screen must not be treated as recognized |
| U2 | Unknown warning/text, workspace mismatch, extra text after footer, incomplete or empty input | ineligible for incomplete/empty policy input; arbitrary screen text is the parser's responsibility | **No key**; no invented recognition/refusal reason. Today's unknown-screen replay emits no event during its observation window; any later startup timeout is separate |
| H1 | Home-folder sentence, no declarations, with any `T` | ineligible whenever `HomeDialog=true`, including empty untrusted output | **No key**; immediate `BlockedAtStart`, naming the home-folder variant (runtime check proposed; real capture missing) |
| H2 | Home-folder sentence plus any recognized declarations, even with every entry in `T` | ineligible whenever `HomeDialog=true` | **No key**; immediate `BlockedAtStart`, naming the home-folder variant; list any untrusted declarations too (capture/check proposed) |

P5 includes `.claude`, `D/child`, uppercase `D`, `D-other`, `D/`, `./D`,
and leading/trailing whitespace; apply the same exactness to both settings
files. Neither confinement nor omitting project settings supplies trust to
this ordinary directory policy. A missing-trust refusal and an unknown screen
are separate outcomes; zero keys is required for both.

`.mcp.json` is not one of this helper's recognized settings files. Even an
exact entry cannot make it eligible here. Existing file-only folder-trust
behavior and the later MCP server consent dialog retain their separate
contracts; this table grants no MCP approval.

## Real fixtures and missing evidence

All four real fixtures are Claude Code **2.1.341**, collected on **2026-12-11
on Linux** using `TestLiveTrustFiles`, a 24×80 terminal, ordinary spec with
no `TrustFiles`, and then `scrub.py`. The shared
[provenance and fixture setup](../../internal/agent/claudecode/testdata/README.md#the-folder-trust-dialog-whose-hooks-warning-names-a-directory-21341-taken-for-2225)
and [VERSION](../../internal/agent/claudecode/testdata/2.1.341/VERSION)
identify them. Skills and agents declare the harmless front-matter
`PreToolUse` hook; the combined fixture adds a `SessionStart` hook in
`.claude/settings.json`. No hook ran during collection.

| Replay ID | Raw dialog (replay all `screen-*.raw` siblings in order) | Declared sources in screen order |
|---|---|---|
| R1 | [skills/screen-04.raw](../../internal/agent/claudecode/testdata/2.1.341/trust_dir_hooks_skills/screen-04.raw) | `.claude/skills` |
| R2 | [agents/screen-04.raw](../../internal/agent/claudecode/testdata/2.1.341/trust_dir_hooks_agents/screen-04.raw) | `.claude/agents` |
| R3 | [skills_settings/screen-04.raw](../../internal/agent/claudecode/testdata/2.1.341/trust_dir_hooks_skills_settings/screen-04.raw) | `.claude/settings.json`, `.claude/skills` |
| R4 | [agents_settings/screen-04.raw](../../internal/agent/claudecode/testdata/2.1.341/trust_dir_hooks_agents_settings/screen-04.raw) | `.claude/settings.json`, `.claude/agents` |

**Missing real evidence:** commands alone and with settings, all home-folder
variants, directory hooks combined with `.claude/settings.local.json` or both
settings files, and multiple directory declarations together. No raw fixture
link is supplied for these cases because none exists on the inspected revision.

[#2332](https://github.com/yousan/hataori/issues/2332) prepared
[no_key_capture_test.go](../../internal/agent/claudecode/no_key_capture_test.go):
`trust_command_hooks`, `trust_command_hooks_settings` and `trust_home` are
**collector setup definitions**, not observed CLI output. Its
[no_key_capture_harness_test.go](../../internal/agent/claudecode/no_key_capture_harness_test.go)
uses `HARNESS EVIDENCE ONLY` output; that is not a dialog capture. Do not run
live collectors for this document, substitute edited skills strings for
commands/home output, or present harness results as real-provider evidence.
Future capture collection and review belong to #855; preserve new real
captures alongside old ones with version, date, platform, terminal size,
setup, raw bytes, keys and event provenance before enabling recognition.

## Procedure for later acceptance

1. Pin the tested revision, OS/architecture, CLI fixture version and fixture
   identity. Record whether this run checks today's refusal, pure policy or
   the parent's future runtime integration. Use fake codec/policy replay for
   existing fixtures; no real CLI launch is needed. Keep case records separate
   across revisions and platforms.
2. For each R1–R4, follow `TestDirectoryHooksDialogFailsTheStart`: construct
   each of its five specs (empty, settings-only trust, all captured sources
   trusted, confinement, no-project-settings), replay every raw chunk through
   `Decode`, and tick after each chunk. Record every `Actions.Keys` byte and
   event with its time relative to `screen-04`. Today's expected result is
   **zero keys**, exactly one `SessionEnded` / `BlockedAtStart`, empty `Trust`,
   and refusal within `screenSettle + 2s` of drawing. The first reason line
   must say hooks and name all sources in the fixture table. Save the complete
   reason separately from the quoted dialog; do not count a timeout as an
   immediate refusal or claim all named sources were actually untrusted.
3. For P1–P5/U1/U2/H1/H2, use complete normalized policy inputs only where
   applicable. Record declarations, `Complete`, `HomeDialog`, exact `T`,
   returned eligibility and ordered untrusted list. Enumerate each subset of
   missing trust entries and every directory/settings combination. This
   policy-level result has keys/events **N/A (pure function)**, not an
   observed runtime no-key or refusal result.
4. Replay today's U1/U2 controls with
   `TestDirectoryHooksUnknownDialogGetsNoKeyOrReason`. Its unknown-directory,
   changed-warning and trailing-text cases are **synthetic mutations** of
   the real skills fixture; the workspace-mismatch case uses that raw fixture
   unchanged. Require **zero keys and zero events** in its tick window and
   record later startup timeout separately if observed. No mutation becomes
   a new real capture. Runtime home tests are **proposed/missing**; both H1
   and H2 require **zero keys** and immediate home-specific refusal once
   independently captured and implemented, regardless of `T`.
5. After the parent's runtime integration and evidence exist, repeat each
   recognized ordinary case with all entries trusted and each missing subset.
   Record the exact key sequence and cursor observations. For eligible dialogs
   the required behavior follows the existing startup mechanism: wait for a
   settled recognized screen, move toward Yes, then confirm only after the
   cursor is observed there. Do not assert a fixed Down/Enter count from the
   existing refusal captures: no answered directory capture exists. For
   missing-trust cases require **zero keys**, immediate `BlockedAtStart`,
   hooks reason and exactly the named untrusted declarations; distinguish
   these from today's unconditional refusal. For U1/U2/H1/H2 always require
   **zero keys**. Unknown text never becomes trusted just because its strings
   occur in `T`.
6. Attach scrubbed logs, test command/exit, raw fixture identity and evidence
   references to each executed record. Record absent prerequisites as NOT RUN
   with the missing evidence, never as PASS. A changed trusted-answering test
   must fail against the pre-integration implementation; today's unconditional
   refusal test is a baseline and will need the parent's intentional update.

## Focused checks and negative controls

These selectors exist at the inspected revision. They are commands for later
verification, **not executed acceptance evidence in this document**:

```sh
GOMAXPROCS=4 go test ./internal/agent/claudecode -count=1 -run '^TestDirectoryHooks(DialogFailsTheStart|UnknownDialogGetsNoKeyOrReason)$'
GOMAXPROCS=4 go test ./internal/agent/claudecode -count=1 -run '^TestDirectoryTrustPolicy(DecisionTable|ExactEntries|UnknownAndEmpty|LaunchOptionsDoNotSupplyTrust)$'
```

The [policy tests](../../internal/agent/claudecode/directory_trust_policy_test.go)
cover the exact entries, every missing subset, incomplete/home flags and
launch-option independence. Their home cases are normalized boolean inputs,
not real home-dialog recognition. Real commands/home runtime checks and
trusted-answering integration selectors are **proposed; no existing test
name or executable command is claimed**. Collector harness tests establish
collection mechanics only and cannot close those gaps.

For a later authorized negative-control run, use a disposable development
checkout with no other work and keep the mutation diff as evidence:

- Replace exact membership with prefix/case/path-normalized matching. Require
  `TestDirectoryTrustPolicyExactEntries` to fail on the near-match inputs;
  retaining an exact declaration while only the trust entry varies isolates
  membership from the known-declaration allowlist. Restore before the next run.
- Remove the `!input.HomeDialog` guard. Require
  `TestDirectoryTrustPolicyDecisionTable` to fail for a complete home input
  whose declarations are all trusted. Empty input alone cannot prove this
  guard because the nonempty-declaration guard would still refuse it.
- Once real home fixtures and runtime checks exist, make the runtime treat a
  home screen as an ordinary fully trusted screen; the proposed H1/H2 checks
  must detect any key or missing immediate home-specific refusal. Do not use
  edited terminal strings as the real fixture for this control.

Each control must fail with the guard removed and pass after restoration.
Record mutation, failing assertion and restored revision. No mutation or
negative-control execution is part of #2450.

## Blank evidence matrix

Copy/expand rows per spec, trust subset, variant and platform. A row is PASS
only for its stated layer and revision after the observation matches the
expected result. NOT RUN means unexecuted or missing a prerequisite; FAIL
means executed and violated the expectation. Document inspection is not
runtime acceptance. `—` below is an empty field, not an observation.

| Case / layer | Tested revision | Fixture / platform | Action / exact trust input | Expected result | Observed result | Evidence | PASS/FAIL/NOT RUN |
|---|---|---|---|---|---|---|---|
| R1 baseline | — | skills raw / — | Five replay specs | 0 keys; one immediate hooks refusal naming skills; empty Trust | — | — | NOT RUN |
| R2 baseline | — | agents raw / — | Five replay specs | 0 keys; one immediate hooks refusal naming agents; empty Trust | — | — | NOT RUN |
| R3 baseline | — | skills_settings raw / — | Five replay specs | 0 keys; one immediate hooks refusal naming settings and skills; empty Trust | — | — | NOT RUN |
| R4 baseline | — | agents_settings raw / — | Five replay specs | 0 keys; one immediate hooks refusal naming settings and agents; empty Trust | — | — | NOT RUN |
| P1–P3 policy | — | normalized inputs / — | All exact entries present | eligible; untrusted empty; keys/events N/A | — | — | NOT RUN |
| P4 policy | — | normalized inputs / — | Every missing subset | ineligible; exact ordered missing list; keys/events N/A | — | — | NOT RUN |
| P5 policy | — | normalized variants / — | Each near match, both positions | ineligible; unmatched/unknown declaration; keys/events N/A | — | — | NOT RUN |
| U1/U2 baseline | — | skills raw + labeled mutations / — | Unknown directory/warning, workspace, footer | 0 keys and 0 events in replay window | — | — | NOT RUN |
| U1/U2 policy | — | unknown/incomplete/empty inputs / — | Even list unknown entry in T | ineligible; keys/events N/A | — | — | NOT RUN |
| H1/H2 policy | — | normalized home inputs / — | Empty and all-trusted declarations | ineligible regardless of T; keys/events N/A | — | — | NOT RUN |
| H1 runtime proposed | — | MISSING real home raw / — | Home without declarations, any T | 0 keys; immediate home-specific BlockedAtStart | — | — | NOT RUN |
| H2 runtime proposed | — | MISSING real home+hooks raw / — | Home with declarations, all/missing T | 0 keys; immediate home-specific refusal; name untrusted entries | — | — | NOT RUN |
| Commands runtime proposed | — | MISSING real commands raw / — | Alone/with settings; all/missing T | Recognized all-trusted ordinary: Yes; otherwise 0 keys, immediate hooks refusal naming untrusted entries | — | — | NOT RUN |
| Local/both settings, multiple directories proposed | — | MISSING combined raw / — | All/missing T | Same exact-membership decision for every named entry | — | — | NOT RUN |
| R1–R4 future integration | — | Existing raw / — | All/missing T after parent integration | All-trusted: observed Yes path; missing: 0 keys and immediate refusal naming untrusted entries | — | — | NOT RUN |
| Exact-membership negative control | — | Policy near matches / — | Mutate membership, then restore | Targeted failure under mutation, pass restored | — | — | NOT RUN |
| Home negative controls | — | Policy; runtime raw MISSING / — | Remove home guard, then restore | Targeted failure under mutation, pass restored; runtime always 0 keys when restored | — | — | NOT RUN |

For each runtime row attach keys sent (including an explicit empty byte list),
event kind/reason, full blocked-start text, named untrusted declarations (or
N/A with the layer distinction), timing and any later timeout separately.
Retain #855's original criteria and owner decisions, required provider reviews,
normal reviewed merge, final-head and actual-main gates. Preparing this matrix
closes none of those parent gates. A required Claude review remains pending
until independently supplied; a Codex review cannot replace it.
