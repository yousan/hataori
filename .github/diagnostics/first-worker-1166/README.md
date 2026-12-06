# Separate hosted first-worker diagnostic entry

These are unexecuted source drafts for #1166. No workflow is installed or registered by these files. There is no arbitrary command, revision, URL or test-selection input.

## Files and intended publication paths

Stage A would publish the reviewed payload at `.github/diagnostics/first-worker-1166/`: `bootstrap.py`, `capsule.json`, `packaging.py` and the readable `payload/` sources. The capsule is data-only canonical JSON with base64 file contents, fixed names, sizes and hashes. It includes no archive ownership attributes or machine paths. Its manifest covers only sanitized public payload files; internal ownership, session and reviewer records are excluded.

Stage B would register the separately reviewed `.github/workflows/first-worker-diagnostic.yml`. Its constant payload revision must first be replaced with the actual immutable Stage A commit ID. The entry pins that commit plus bootstrap, capsule and manifest SHA256 values. The workflow cannot include its own future commit SHA; the eventual registration commit and exact final reviews are verified externally before one dispatch. No revision ID or provenance is invented here.

Changing the unassigned payload revision changes the entry bytes and requires review of those final bytes. A mutable branch name, candidate-provided digest or dispatch input is not a substitute for the immutable publication pin. The draft refuses before acquisition when the revision is unassigned.

## Execution contract, after separate authorization

The entry is manual-only, restricted to the repository's main ref and attempt 1, with one `macos-latest` job and `contents: read`. No secrets, environment approval bypass, provider identity or deployment capability is supplied. Tooling and artifact actions are pinned. The ten-minute job budget bounds setup and the unchanged 150-second test invocation; it does not alter any existing suite or fixture deadline.

The inline loader retrieves only the two constant public payload paths at the pinned revision. It disables proxies/redirects, bounds responses and verifies hashes before writing/executing the bootstrap. It never forwards raw download/process errors. The bootstrap verifies the capsule and materializes one new private payload directory and a new clean checkout of source `8a81b7b26108aa8b538497383ebbe13c3170b5a1`, tree `288bda14f91e8e9a0bacf143a027f65a180f8679`. Git output is suppressed; no Git credential is supplied. The only test command is the fixed two-test invocation in the payload.

The bootstrap validates safe artifacts independently before the loader exposes the fixed artifact paths to the upload step. Failed tests remain a failed job even when their sanitized evidence can be uploaded. A missing or invalid capture is incomplete, never passing evidence. No whole-directory artifact, raw log, fixture state or private identifier is retained in the upload.

The capture's own identity-checked instrumentation cleanup is unchanged. The bootstrap does not delete any checkout, working root or payload, and adds no process inspection, signal or broad cleanup. Its newly created hosted-runner files remain until VM disposal; only the two validated bounded diagnostic files are eligible for one-day artifact retention.

## Existing policy and boundaries

This is a separate diagnostic entry, not reuse of CI, integration proof, native listener proof, tmux or desktop workflows. Existing workflow and mirror files are unchanged. The main CI policy treats `.github/` as code and retains required independent/provider/authority review, full ready-head Linux/macOS/applicable compatibility and actual merged-main gates. This diagnostic does not replace or waive them, close the failed main gate, establish a cause or authorize rollout.

Remaining prerequisites are separately authorized publication of Stage A, its actual immutable revision, final entry review after that pin is bound, normal registration/merge gates, exact registration provenance and one authorized dispatch. All are unassigned/unperformed in this source-only preparation.
