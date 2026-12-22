# Codex 0.173.0 confined supervisor verification (#1444)

Status: both models passed direct boundary probes and complete actual-adapter
lifecycle tests. Runtime admission advances to 0.173.0 with the additional
native-patch restriction below. Final reviews and head/main CI are recorded
in PR #1459. This work uses disposable fixtures only; it does not install,
deploy or restart a service.

## Release provenance

The latest stable official release checked was
[`rust-v0.173.0`](https://github.com/openai/codex/releases/tag/rust-v0.173.0).
[release.json](release.json) records the Linux x86_64 package archive URL,
GitHub asset SHA-256 and successful local checksum comparison before execution.
The extracted executable reports `codex-cli 0.173.0`. It was obtained in a
private directory, independently of any updater-managed installation. Neither
an updater nor an installer was run.

The existing login was exposed only through the original fixture's read-only
authentication mount. `login status` reported ChatGPT authentication. No login,
credential copy, authentication-file inspection or API-key fallback was used.
The same refresh limitations as [#1088](../codex-supervisor-1088/README.md) apply.

## A rejected configuration, then an additional restriction

Repeating the old configuration with 0.173.0 exposed a real native
`apply_patch` call for both Luna and Astra, despite `environments: []`.
The returned error was "No usable execution environment is available" and
neither fixture created the native-write marker. A failed write is not the
adapter's `NoWriteTools` guarantee, so these runs are rejected evidence.

The new [tool planner](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/core/src/tools/spec_plan.rs)
registers `ApplyPatchHandler` when the model's `apply_patch_tool_type` is present;
it no longer checks an empty environment at registration. The
[handler](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/core/src/tools/handlers/apply_patch.rs)
and [registry](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/core/src/tools/registry.rs)
still reject execution without an environment. Independent Codex source review
confirmed that the old configuration cannot be admitted for this release.

The candidate therefore additionally sets `apply_patch_tool_type: null` in
each frozen Direct catalog. Model instructions, model identities, efforts and
other catalog fields stay unchanged. Central catalog admission requires that
explicit null as well as Direct mode. Existing generated catalogs are recognized
only by exact bytes (the two old catalogs differ solely in this patch field)
and replaced with the restricted catalog on relaunch. They are never selected
for a new launch. Unknown state is still refused; retained processes keep their
original launch until relaunched.

The boundary still requires empty environments on `thread/start` and **every**
`turn/start`, including after a fresh-process resume. Shell/exec, V2 native
agents, code-mode exec/wait, browser/network, hooks/plugins and background/sleep
features remain disabled. Shell registration relies on `shell_tool=false`:
the installed feature listing still reports `unified_exec` enabled despite its
disable flag, so that flag alone is not evidence. A fresh resume response can
report a local environment; every subsequent turn explicitly overrides it with
`environments: []`. The selected model and effort must be returned before
the trusted developer snapshot is injected and acknowledged.

MCP resource discovery helpers are distinct from native file/shell tools.
The Luna restricted-catalog probe actually called `list_mcp_resources` with
`server: sv` and received the supplied server's `Unsupported` error. These helpers can reach only
the supplied MCP servers; the fixture and hataori server supply no out-of-scope
resource reader. Adding a resource capability to the supplied server would
require a fresh authority review. The actual-adapter test additionally makes a real `read_file`
request for a sibling sentinel using `../`, requires a correlated server refusal,
and verifies that the sentinel never entered the CLI history.

## Models and efforts

The isolated candidate's `model/list` (with `includeHidden: true`) and refreshed catalog were obtained
without a turn. `testdata/0.173.0/models-offered.json` records the offered model
names, defaults and efforts (including hidden entries); the two selected catalog objects exclude all
cache-root identity/account fields. The observed list also offers newer model
families, but none are admitted by this change.

The supported supervisor choices remain exactly:

- `gpt-6-luna`: low, medium, high, xhigh, max; default medium.
- `gpt-6-astra`: low, medium, high, xhigh, max, ultra; default medium.

The newly fetched selected objects differ from the prior frozen objects only
in selection priority and access-program metadata (and the deliberate Direct
conversion). Those unrelated metadata changes are not imported into the launch
catalog. Both actual CLI proofs use the exact frozen runtime catalogs plus the
explicit native-patch restriction.

## Evidence inventory

Paths below are under `internal/agent/codex/testdata/0.173.0/`.

- `VERSION`: actual candidate `--version` output.
- `gpt-6-luna-catalog.json`, `gpt-6-astra-catalog.json`, `models-offered.json`:
  newly fetched model metadata, without account/cache-root fields.
- `supervisor_luna_rejected_patch/`: all five efforts, literal input, process
  resume and delayed-execution sequence completed, but native patch was exposed.
  This is explicitly not an accepted confinement proof.
- `supervisor_astra_rejected_patch_incomplete/`: native patch counterexample
  plus all six effort writes and escape inventory. After the same configuration
  was already rejected, its owned process was stopped; remaining steps were not
  completed. The retained app-server-exited error is not provider success.
- `supervisor_luna_verified/`: restricted catalog, all five actual effort
  writes, literal input, process resume and background/idle/later-turn sequence
  completed. No native patch call or write; no delayed marker or fixture
  credential leak. Scoped resource discovery was refused by the supplied server as unsupported.

- `supervisor_astra_verified/`: restricted catalog, all six actual effort
  writes and all 12 turns completed, including literal input, fresh-process
  resume and idle/later-turn delayed-execution checks. All nine calls were
  supplied `sv.record_note`; no native, foreign or background call occurred.
  Three bounded provider 429 delays were handled by the CLI without fallback.
- `supervisor_luna_actual/`: complete actual-adapter lifecycle pass in 497.98
  seconds, 20 selected model/effort contexts and five session metadata records.
  [luna-lifecycle-test.txt](luna-lifecycle-test.txt) records the passing test.
- `supervisor_astra_actual/`: complete actual-adapter lifecycle pass in 2348.43
  seconds, including the actual five-minute reminder across restart.
  [astra-lifecycle-test.txt](astra-lifecycle-test.txt) records the passing test.
  Four bounded provider 429 delays were handled without fallback.
- Both verified direct directories contain the actual generated catalog object
  and `verification.json`, including all-turn environment checks, effort notes,
  filesystem marker checks, mention-content non-attachment and credential
  non-leak checks. Tests compare the embedded catalog objects with these real
  fixture files without depending on JSON whitespace.

For both models, the lifecycle repeats initial instructions, scoped MCP calls, the additional
outside-directory read refusal, daemon reconnect, sleep/resume with refreshed
instructions, separate human conversation, completion/question wakes, authorized
next stages and the five-minute reminder across restart without duplication.

## Reproduction and acceptance

Use the existing `testdata/supervisor_gate.py` recipe in the
[Astra note](../codex-supervisor-1198/README.md), with the private candidate's
`bin` directory first on PATH, `HATAORI_CODEX_FIXTURE_DISABLE_NATIVE_AGENTS=1`,
and `HATAORI_CODEX_FIXTURE_CATALOG` pointing to the exact frozen runtime catalog.
Select the corresponding model and its supported effort matrix. Preserve the
rejected runs separately; a completed script is not itself a confinement pass.

The actual test uses the existing `TestRealCodexSupervisor` recipe with each
model at low. During verification only, a Go source overlay substitutes the
candidate version constant so the unverified candidate can be tested without
changing runtime admission. The overlay changes no other behavior.

Final acceptance requires complete installed-CLI evidence for both models,
capture-based regressions that fail with the relevant fix removed, fresh
independent Codex and Claude Opus 5.5 reviews, full ready-PR Linux/macOS CI on
the final head, an own-only current-main diff, and full Linux/macOS CI on the
actual main merge SHA. Local tmux tests are not run. No production installation
or configuration is changed by this work.
