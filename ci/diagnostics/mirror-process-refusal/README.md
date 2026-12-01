# Fixed mirror process-refusal observation

This is diagnostic infrastructure for #1180, not a product repair or CI
acceptance result. The cause of the original Linux refusal is unknown. The
separate first-worker macOS failure and existing issue/merge gates remain.

The distinct manual entry is
`.github/workflows/mirror-process-refusal-diagnostic.yml`. It has no inputs,
read-only repository permissions, one `ubuntu-latest` job and attempt-one,
repository/default-branch guards. It is independent of existing workflows
and the first-worker macOS entry. Registration or a valid pin does not by
itself authorize an observation; an operator must select one exact run.

## Immutable source and transport

The source is fixed at `8f014546d940bcd466162021c8fff614b4922523`, tree
`93c3c21ee9aa9a2539360806ce8b8f3893676460`, with Go 1.27.4 linux/amd64.
The accepted observer patch remains byte-identical at SHA256
`999f644822c8a8300cea3829f8f03849a98070553fcafe555509a81be5333f63`.
It changes only three test files. Product/removal/mirror policy, existing
negative tests, protocol, dependencies and old assets are unchanged.

The patch is explicit plaintext data in `payload/observer1180.patch`. It
is not a duplicate Go package or an audit exception. The normal source and
removal audit remain at their original paths when the patch is applied.
The bootstrap verifies source/tree/baseline hashes, performs a checked
application and verifies exactly the three accepted changed-file hashes
before any invocation. No other branch is imported.

`packaging.build` is a pure deterministic transform. The payload manifest
hashes the three payload inputs, excluding itself. The capsule includes
that manifest and those inputs, excluding the bootstrap. The bootstrap
pins both resulting hashes. Thus Stage A can publish these payload files
without a workflow or circular self-reference.

Stage B must bind Stage A's **actual immutable commit** in the new entry,
then obtain final-bound entry reviews and required checks before any
separately authorized registration/execution. The prepared revision is
`UNASSIGNED_PENDING_STAGE_A`: both the shell and loader reject it, zero,
floating refs and malformed values before observation. No revision is
invented, and no arbitrary command, revision or URL input is accepted.

## Observation and data boundary

The existing Linux namespace/reaper command is retained:

```text
sudo --preserve-env=HOME,CI unshare --pid --fork --mount-proc
  setpriv --reuid=<job-user> --regid=<job-group> --init-groups
  env PATH=<job-path> LD_LIBRARY_PATH=<job-library-path>
  tini -- go test -p 1 -timeout 30m ./...
```

There is one complete suite invocation, no selected-test shortcut, retries,
shuffle, count flag, GOMAXPROCS override or increased Go timeout. All
packages preceding workspace in that invocation remain. The separate
earlier workerssh-only setup test is not rerun: it was outside this PID
namespace. Scheduler timing, prior processes and the original runner image
cannot be reconstructed, so this is a discriminating observation only.
Setup uses the same Python/Go and tmux/tini/sshd dependency roles; an absent
required lsof/unshare/setpriv/tini refuses. The job has a 60-minute outer
bound; it does not alter the existing per-package Go deadline.

All raw suite stdout/stderr is consumed only in memory and discarded.
The parser bounds a line to 4096 bytes, total raw processing to 8 MiB and
retains at most one fully allowlisted observer line under the target
failure. Overflow, duplicates, unknown framing or missing package outcome
produce an incomplete summary, never acceptance. Buffered raw bytes are
never written as a diagnostic log or forwarded to the Actions console.

The only artifact is `output/summary.txt`, at most 1024 bytes, containing
fixed enum fields and optionally the validated observer enum line. No raw
PID/path/proc data, command line, environment, Git errors, logs or scratch
directories are uploaded. The loader independently checks the bootstrap
validation marker; only then can the one-day summary artifact be uploaded.
The entry, bootstrap and capture emit only fixed status markers.

Pass, cache, absent marker, unknown and non-recurrence stay inconclusive.
A failed suite remains failed. This route does not infer cause, change
removal permission or discharge READY/main gates. Fixture cleanup remains
the existing tests' cleanup. No process is killed/reaped specially by this
instrumentation, no workspace is removed by the bootstrap, and remaining
scratch belongs solely to the disposable hosted job.
