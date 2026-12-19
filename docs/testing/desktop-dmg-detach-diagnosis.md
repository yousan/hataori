# Desktop DMG busy-detach diagnosis

This is the evidence-preparation child [#2498](https://github.com/yousan/hataori/issues/2498)
of [#2481](https://github.com/yousan/hataori/issues/2481). It is not a causal
finding, a repair or execution evidence. Source checked against merged main
`7b69699ac2d9e1ff22ab93c0ccf5b91964de9b42`.

[#2482](https://github.com/yousan/hataori/issues/2482) owns the diagnostic
implementation. Its draft [PR #2489](https://github.com/yousan/hataori/pull/2489)
was open and unmerged at the checked revision, so its proposed output is
**PENDING** here: nothing below requires, names or edits its schema. When it
merges, map its fields onto the receipt below without changing either.

The design's [section 7.4 H–I](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl)
remains authoritative for packaging on standard hosted macOS runners, for not
re-running queued macOS jobs and for evidence gates. This document launches no
packaging, requests no CI rerun, and changes no retry count, wait, `-force`
use, timeout, cleanup or ownership check. Execution, the cause and its repair
stay on #2481. This document neither makes the parent ready nor closes it.

## Source map

Paths are relative to this document. Symbols, not line numbers, identify the
boundary; recheck them against the receipt's commit. Line numbers appear only
where the original stack trace quotes them.

| Source | Symbols and role |
| --- | --- |
| [Packaging](../../desktop/scripts/package.mjs) | `mounted`: attach, `confirmAttached`, `use`, then `detach` in `finally`. `work`/`writable`/`mountpoint`: one `dmg-layout-*` directory, removed by `rm` only after both mounts detached. |
| [Detach](../../desktop/scripts/dmg-detach.mjs) | `attachedDevice`, `confirmAttached`, `detach`: the image counts as detached only when the image listing no longer has its path. |
| [Retry](../../desktop/scripts/hdiutil.mjs) | `hdiutil`, `retryHdiutil`: at most 4 commands, waits of `attempt * 1000` ms, `-force` only on the 4th `detach`, `onError` and `retryArgs` hooks. |
| [Image listing](../../desktop/scripts/hdiutil-info.mjs) | `hdiutilInfo` (`hdiutil info -plist`), `parsePlist`, `ownedDevice`: one whole-disk `/dev/diskN` for the exact image path, `null` only for a fully read listing without it, an error otherwise. |
| [Workflow](../../.github/workflows/desktop.yml) and [hosted check](../../desktop/scripts/hosted-check.sh) | Job `desktop-macos`, matrix `macos-15` and `macos-15-intel`, step `bash desktop/scripts/hosted-check.sh`, which ends with `npm run make --prefix desktop` (`node scripts/package.mjs`, [package.json](../../desktop/package.json)). |
| [Detach tests](../../desktop/test/dmg-detach.test.mjs), [retry tests](../../desktop/test/hdiutil.test.mjs) | Replay captured output from [`testdata/`](../../desktop/test/testdata/): `detach-eject-busy.json`, `detach-busy-missing.json`, `convert-eagain.json`, and the constructed `hdiutil-info-constructed.plist`. |

## The two detach paths

Both paths go through `mounted(image, mode, use)` with the same `mountpoint`
(`<work>/mount`). They differ by image and phase.

| Phase | Call in `package.mjs` | Image path the listing must name | `use` |
| --- | --- | --- | --- |
| Writable layout | `mounted(writable, '-readwrite', ...)`, after `retryHdiutil(['create', ...])` | `<work>/layout.dmg`, `work` already resolved by `realpath` | `writeFinderLayout(mountpoint)`, then `/bin/sync` |
| Final read-only | `mounted(await realpath(dmg), '-readonly', ...)`, after `convert` and `hdiutil verify` | `realpath` of `desktop/out/hataori-<version>-<arch>.dmg` | `verifyFinderLayout(mountpoint)` |

Each `mounted` call:

1. Runs `/usr/bin/hdiutil attach <mode> -noverify -noautoopen -nobrowse -mountpoint <mountpoint> <image>` and echoes its stdout. If attach fails, no detach runs.
2. `attachedDevice` takes the whole disk (`/dev/diskN`) of the one line whose third field is the mount point.
3. `confirmAttached` reads the listing once; `ownedDevice(listing, image)` must equal that device. This proves the listing names this image by this exact path before detach relies on its absence.
4. Runs `use`, then always `detach(mountpoint, { image })` in `finally`. A detach error thrown there replaces an earlier error from steps 3–4, so a receipt must not assume the reported error is the first one.

`detach` passes `retryHdiutil` the arguments `['detach', mountpoint]` and two hooks:

| Step | What runs | Outcome |
| --- | --- | --- |
| Attempt 1 | `hdiutil detach <mountpoint>` | Exit 0: done, no listing read. |
| After any failed command | `onError`: listing read, `ownedDevice` | `null`: done (the image has gone; any error text is ignored). Read or parse error: that error is thrown, the detach error is not. Still listed: go on. |
| Classification | `busy` = exit status 16 or `resource busy` in stderr/stdout | Not busy: the original error is thrown at once. Busy on attempt 4: the attempt-4 error is thrown. |
| Wait | log `hdiutil detach: busy; retry <n>/4[ with -force] in <ms>ms`, sleep 1000, 2000, 3000 ms | Bounded: 6 s of waits in all. |
| Before attempts 2–4 | `retryArgs`: listing read again | `null`: done, no command. Read error: thrown. Otherwise the target is the device the listing ties to the image now, never an earlier name. |
| Attempts 2–3 | `hdiutil detach <device>` | As above. |
| Attempt 4 | `hdiutil detach -force <device>` | As above; its failure, if the image is still listed, is terminal. |

So a run reads the listing at most 8 times (1 in `confirmAttached`, up to 4 in
`onError`, 3 in `retryArgs`) and runs at most 4 detach commands. The listing
cannot compare and detach in one step; a device name freed and reused between a
read and the command remains possible (the window is one process start), as the
source comment says. A failed detach leaves `work` in place; the runner is
disposable and nothing removes it later.

## The original failure, kept separate

| Record | Run / job / attempt / SHA / runner | What it establishes; what is missing |
| --- | --- | --- |
| **Original failure** (#2481) | Workflow `Desktop` (`.github/workflows/desktop.yml`), event `push`, branch `train/issue-2462-proof-3`, [run 49284011130 attempt 1](https://github.com/yousan/hataori/actions/runs/49284011130/attempts/1), [job 151636118987](https://github.com/yousan/hataori/actions/runs/49284011130/job/151636118987) `desktop-macos (macos-15-intel)`, head `3e88728adc9f8f1e08a509b79df7df03a6712f33`. macOS 15.8.3, image `macos-15` 20261207.0896.2, Node.js v24.22.1. | See below. |
| Same SHA, other architecture | Same run, [job 151636118963](https://github.com/yousan/hataori/actions/runs/49284011130/job/151636118963) `desktop-macos (macos-15)`; image `macos-15-arm64` 20261207.0585.1 | Passed with no `busy; retry` line. Says nothing about the Intel job's volume. |
| Other SHAs of the same change | [Run 49283999698](https://github.com/yousan/hataori/actions/runs/49283999698) (`93593a7f6615a9d1c20e4d5db006d5f52d785e34`, Intel job 151635351641) and [run 49284007133](https://github.com/yousan/hataori/actions/runs/49284007133) (`f986ecb35d4177c5be3afb6d66d5ea80e0c67915`, Intel job 151635577008) | Both macOS jobs passed with no `busy; retry` line; their Intel jobs ran the same image version as the failure. A pass is not a negative control: it records no holder or listing state, and it does not explain or undo the failure. |
| Earlier captured fixtures | `detach-eject-busy.json` (run 47759571470, job 146431673496) and `detach-busy-missing.json` (run 47047541329 attempt 2) | Earlier, different runs, used as replay input by the detach tests. Not this failure and not evidence about it. |
| Go test fixtures, a different subject | [#1744](https://github.com/yousan/hataori/issues/1744) (`internal/workspace`, `case_insensitive_clone_test.go`) and [#1756](https://github.com/yousan/hataori/issues/1756) (`internal/worker`, `case_insensitive_identity_test.go`) | Same `hdiutil` exit 16 text, but Go test cleanup of test-owned images with their own retry rule (`clone_detach_test.go`, `identity_detach_test.go`), not `desktop/scripts/package.mjs`. No shared cause is established; do not merge their evidence with this one. |

Scripts `package.mjs`, `dmg-detach.mjs`, `hdiutil.mjs` and `hdiutil-info.mjs`
are identical between the failing head and the checked main revision. The job
log of the original failure, bounded and verbatim (absolute runner paths are
shortened to `.../`):

```text
12:59:32.26Z created: .../desktop/out/dmg-layout-TC2MNn/layout.dmg
12:59:34.34Z /dev/disk2          	GUID_partition_scheme
12:59:34.35Z /dev/disk2s1        	Apple_HFS                      	.../desktop/out/dmg-layout-TC2MNn/mount
12:59:36.81Z hdiutil: couldn't eject "disk2" - Resource busy
12:59:36.84Z hdiutil detach: busy; retry 2/4 in 1000ms
12:59:37.91Z hdiutil: couldn't eject "disk2" - Resource busy
12:59:37.94Z hdiutil detach: busy; retry 3/4 in 2000ms
12:59:40.03Z hdiutil: couldn't eject "disk2" - Resource busy
12:59:40.07Z hdiutil detach: busy; retry 4/4 with -force in 3000ms
12:59:43.18Z hdiutil: couldn't eject "disk2" - Resource busy
Error: hdiutil detach failed (16)
    at hdiutil (.../desktop/scripts/hdiutil.mjs:9:25)
    at retryHdiutil (.../desktop/scripts/hdiutil.mjs:32:14)
    at async mounted (.../desktop/scripts/package.mjs:81:5)
    at async .../desktop/scripts/package.mjs:94:1 {
  status: 16,
  stdout: '',
  stderr: `hdiutil: couldn't eject "disk2" - Resource busy\n`
}
```

What the code lets one read from it:

- **Phase: writable layout.** `package.mjs:94` is the `mounted(writable, '-readwrite', ...)` call, the attach line names `dmg-layout-TC2MNn/mount`, and no `convert` had run. The final read-only path was not reached.
- **Image state: verified still attached at the last read.** The thrown error is the attempt-4 (`-force`) error. That is only thrown after `onError` read the listing without error and `ownedDevice` still tied `layout.dmg` to one whole-disk device. Earlier, `confirmAttached` had passed and the three `retryArgs` reads had each found the image.
- **Bounded:** four commands over about 6.4 s, about 11 s from `create` to the error. All nine `PASS desktop hosted ...` proofs had passed before `npm run make`.
- **Missing:** the device each retry targeted, the listing contents, whether the volume was still mounted at `mountpoint` after attempt 1 (a detach by mount point can unmount and still fail to eject), anything about processes, open files or system services, and any state after the error. They were never recorded; they stay **UNKNOWN**, not absent.

No cause is established. In particular, nothing recorded supports or rules out
Finder, Spotlight indexing, the layout write, `sync` or any other holder.

## Decision table

Read the rows for the receipt's terminal state, from the error and the last
listing read **before** the error was thrown. Apply the holder rows
independently. A failed detach stays a packaging failure in every row; the
original failure stays failed whatever a later read shows.

| Receipt signature / state | Supported interpretation | Next smallest observation, only if #2481 later authorizes it |
| --- | --- | --- |
| Terminal `hdiutil detach failed (16)` with busy stderr, thrown after attempt 4 (**verified still attached**) | The listing tied the image path to a whole-disk device after `-force` failed. The image was attached at that read. This is the original failure's row. | Bounded holder evidence for that owned device and mount point only, taken before the process exits; see the evidence list. |
| Terminal non-busy detach error, image still listed (**verified still attached**) | A different signature: thrown at once, no retry. Not a recurrence of the original. | Record the exact status and stderr; compare with the captured fixtures before any parser change. |
| Detach returned because the listing had no such image (**verified absent**) | The image had gone at that read; packaging continued. Not a failure, so no row of this table applies to that run. | None. A pass is not evidence about another run. |
| Error from `hdiutil info`, `plist: ...` or `hdiutil info: ...` during detach (**unknown/unreadable**) | The image state is unknown. The listing error replaced the detach error, which is not lost evidence of absence. Detach correctly stopped before any further command. | Record the listing's exit status and bounded stderr/stdout, and the last detach error if retained elsewhere. Do not treat it as detached. |
| `confirmAttached` mismatch or attach failure | A different boundary: before `use`. Attach failure runs no detach. A mismatch still runs detach, which can replace the mismatch error. | Record both errors separately if both occur. |
| A read **after** the terminal error shows the image absent (later step, later job, later rerun) | Not retroactive success. It does not show when the image went, nor that detach would have succeeded. | Keep it as a separate timed record linked to the original. |
| Holder evidence missing, empty because not collected, or from an unknown tool | Holder is **UNKNOWN**. Missing evidence is not "no holder". | Collect bounded holder evidence in a later authorized run. |
| Holder evidence names processes or open files for the owned mount point | A candidate only. It shows that something had the volume open at that moment, not that it caused the busy eject. | A follow-up must show the busy eject depends on it (for example, it recurs with that holder and not without), with the original receipt kept. |
| Holder evidence names nothing, but its tool ran and reported success | Only that tool's view was empty at that moment. Kernel or service holders outside its view remain unknown. | Record the tool, its scope and its exit status; do not infer a cause from absence. |

No row names Finder, Spotlight, indexing or the layout write as a cause.

## Evidence a causal follow-up needs

Each item is recorded per attempt. An item not collected is written
**UNOBSERVED** with the reason.

- Identity: workflow file and name, event, run id, run attempt, job id and name, head SHA, runner OS version, runner image name and version, architecture, Node.js version.
- Phase: writable layout or final read-only, shown by the image path and by the `package.mjs` call in the stack.
- Original error: the thrown message, status, stdout and stderr, verbatim and bounded; every `busy; retry` line with its timestamp.
- Owned-image state: the image path, the device from `hdiutil attach` stdout, the device `confirmAttached` read, the device each `retryArgs` read returned, and the result of each `onError` read (listed with device, absent, or the listing error), with timestamps.
- Mount state: whether `mountpoint` was still a mount point after each failed command.
- Holder evidence, bounded: limited to the owned mount point and device, taken before the process exits, with the tool, its arguments, exit status and output size limit recorded. No system-wide listing, no change to the runner, no `sudo`.
- Provenance: whether this is the original failure, a later rerun or a forced diagnostic check, and a link to the original receipt.

#2482's diagnostics, once merged, may supply some of these. Until then they are
**PENDING**, and fields it does not supply stay **UNOBSERVED**.

## Receipt template

One receipt per attempt; never overwrite the original with a rerun. All fields
below are currently **NOT RUN**.

```text
Receipt status: NOT RUN
Record class (original failure / later rerun / forced diagnostic check): NOT RUN
Related original receipt (never replace it): NOT RUN
Workflow file / name / event: NOT RUN
Run id / run attempt / job id / job name: NOT RUN
Head SHA / source base: NOT RUN
Runner OS version / image name and version / architecture / Node.js version: NOT RUN
Execution authority / owner / remaining retry allowance: NOT RUN
Phase (writable layout / final read-only) and package.mjs call in the stack: NOT RUN
Image path / mount point: NOT RUN
Attach stdout device / confirmAttached device: NOT RUN
Detach commands (args, exit status, stderr, timestamp), in order: NOT RUN
Listing reads (onError / retryArgs: listed with device, absent, or error): NOT RUN
Mount state after each failed command: NOT RUN
Terminal error (message, status, stdout, stderr): NOT RUN
Holder evidence (tool, arguments, scope, exit status, bounded output): NOT RUN
#2482 diagnostic output, if merged (PENDING until then): NOT RUN
Missing facts / why missing: NOT RUN
Decision-table row(s) / interpretation limits: NOT RUN
Next smallest observation and the authority it needs: NOT RUN
Causal hypothesis and its disconfirming observation (not a finding): NOT RUN
Review / parent-owner decision / merge / actual-main references: NOT RUN
```

Scrub secrets, account names and deployment identities before publishing a
receipt.

## Before removing a guard or claiming a repair

A guard here is any current check: the identity check in `confirmAttached`,
absence-only success in `detach`, failing on an unreadable listing, retargeting
by a fresh listing read, the 4-command bound, `-force` only last, and removing
`work` only after both detaches. Before any change relaxes one, or any fix to
#2481 is claimed:

- [ ] The original receipt above is kept unchanged and linked.
- [ ] A recorded cause, with holder evidence, not a pass on a later run.
- [ ] The change keeps every guard above, or the PR states which one it changes and why, with a maintainer decision.
- [ ] No ignored failure, no skipped packaging, no unbounded wait.
- [ ] A regression test under `desktop/test/` replays real captured output stored in `desktop/test/testdata/`, and it fails with the change reverted.
- [ ] Existing detach and retry tests still pass unchanged.
- [ ] Hosted `desktop-macos` passes on both `macos-15` and `macos-15-intel` for the exact head. That job runs only on a push to `main` or `train/**`, not on `pull_request`; no queued macOS job is re-run.
- [ ] The parent's review, merge and actual-main gates are met by their owners.

## Document review

Every repository path and existing command this document names, checked
against `7b69699ac2d9e1ff22ab93c0ccf5b91964de9b42`:

| Path or command | Check |
| --- | --- |
| `desktop/scripts/package.mjs`, `dmg-detach.mjs`, `hdiutil.mjs`, `hdiutil-info.mjs` | Exist; symbols and behaviour as described; identical at `3e88728a...`. |
| `desktop/package.json` | `make` is `node scripts/package.mjs`; `test` is `node --test --test-concurrency=1 test/*.test.mjs`. |
| `.github/workflows/desktop.yml` | Job `desktop-macos`, matrix `macos-15`, `macos-15-intel`, skipped for `pull_request` events; step `bash desktop/scripts/hosted-check.sh`. |
| `desktop/scripts/hosted-check.sh` | Ends with `npm run make --prefix desktop`. |
| `desktop/test/dmg-detach.test.mjs`, `desktop/test/hdiutil.test.mjs` | Exist; read the four `testdata/` files listed in the source map. |
| `internal/workspace/case_insensitive_clone_test.go`, `clone_detach_test.go`, `internal/worker/case_insensitive_identity_test.go`, `identity_detach_test.go` | Exist; Go test fixtures, separate from desktop packaging. |
| `/usr/bin/hdiutil attach ...`, `hdiutil detach`, `hdiutil info -plist`, `hdiutil create`, `convert`, `verify`, `/bin/sync` | Invoked by the merged scripts as described. |
| `docs/design/overview.md` section 7.4 H–I | Exists. |

Outcomes for this child: packaging **NOT RUN**, desktop tests **NOT RUN**, CI
rerun **NOT RUN**, holder observation **NOT RUN**. The job logs above were
read, not re-executed. No cause, repair or parent completion is claimed.
