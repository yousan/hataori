# Current Codex CLI verification (#1444)

Status: verification in progress. The verified confined launch remains
codex-cli 0.163.0 until fresh evidence supports a change.

Candidate: the official stable release `rust-v0.173.0`. Use the GitHub release
archive in a private disposable directory and verify its SHA-256 against the
release asset digest before execution. No updater-managed installation changes.

Repeat the [original boundary proof](../codex-supervisor-1088/README.md) and
[Astra follow-up](../codex-supervisor-1198/README.md), including actual supported
efforts, native-tool absence, restricted MCP calls, literal input, fresh-process
resume and delayed-execution checks. Repeat the actual adapter lifecycle with
fake chat/workers and preserve sanitized captures under the candidate version.
Existing subscription authentication is mounted read-only for the CLI only;
no authentication content is read or copied by the harness.

Final acceptance requires independent Codex and Claude Opus 5.5 reviews,
full ready-PR Linux/macOS CI for the final head, an own-only current-main diff,
and full Linux/macOS CI for the actual main merge commit. No deployment is
part of this work.
