# Linux test-instance acceptance

Issue #1238 has two separate evidence requirements. The checked-in synthetic
30-minute dump satisfies only the dump requirement. It does not substitute for
real Linux collection or real elapsed cadence. The supervisor explicitly requires
that distinction and authorizes this isolated test only through the existing
hosted Linux CI route. Merge remains held until that run and mandatory real-Claude
acceptance review are complete.

## Existing route and ownership

At main `5a877b17b0b966eb5965e123e94ae7a1bd3fa72c`, the existing
`.github/workflows/ci.yml` Linux `test` job uses `ubuntu-latest` and runs the full
suite in its existing private process namespace. Its command preserves `CI`
through sudo and runs `go test -p 1 -timeout 30m ./...`. Ordinary ready-PR
synchronize and main-push events select this route. No workflow, runner, capacity,
installation, host configuration, dispatch or retry change is made by this PR.
The harness is entirely within `plugins/adminmetrics/**`; runtime/dashboard API
work stays with #1239.

`TestBuiltinLinuxInstanceCadenceCI` is Linux build-tagged. It requires `CI=true`,
a `SUDO_COMMAND` containing the existing `unshare --pid --fork --mount-proc`
invocation, and `SUDO_UID` equal to the current process UID after `setpriv`.
These values are supplied by this existing route, without workflow edits. It therefore skips in ordinary local tests
and is absent on Mac. The environment flag is a routing guard, not an isolation or
authority credential. Never set it manually to run the real collector locally.
Existing authorization is limited to the ephemeral Linux job described above;
any future runner/workflow change requires a fresh authority check.

For clarity, the narrow command **inside that authorized job only, under the same
sudo/unshare/setpriv wrapper shown in the workflow**, is:

```sh
go test -count=1 -timeout 6m ./plugins/adminmetrics -run '^TestBuiltinLinuxInstanceCadenceCI$'
```

This PR does not dispatch that command separately: the existing full-suite command
already includes the test. The safe local command explicitly unsets the guard:

```sh
env -u CI go test -race ./plugins/adminmetrics/...
```

## What actually executes

The test builds and starts the actual plugin executable with an explicit minimal
environment. The build uses the already-cached dependencies/toolchain with
GOPROXY/GOSUMDB off, GOVCS disabled, readonly modules and the local toolchain;
a missing build input fails instead of fetching it. It uses `RealClock`, the production Linux source and real kernel
`/proc/stat`, `/proc/meminfo`, `/proc/loadavg` reads. Filesystem statistics apply
only to the test's temporary data directory on the ephemeral runner. There is no
production daemon connection, production state, real chat service, coding agent,
provider, real credential, DNS request or HTTP endpoint.

An isolated Unix control fixture authenticates a random synthetic token before
sending `plugin_started` and answering the granted `Threads` operation. Its fake
chat/agent model contains two static running states and one completed state; it
does not execute actual agent turns. The peer implements only this synthetic
exchange, not the daemon's `wire.Peer`. The expected running count is exactly two. The fixture is the only listener;
the plugin itself still only dials. This is an isolated acceptance fixture, not a
new runtime listener or a test of the future dashboard-view API.

The test waits for four consecutive minute observations. The first CPU point must
be the real counter warmup gap; the next three CPU points and all four observations
of the other eight metrics must be finite, nonnegative, available values. Memory,
swap and CPU range invariants and the known session count are checked. No load is
artificially generated to manufacture a CPU value.

For each observation, it checks the actual stored record and its UTC boundary.
It measures three elapsed intervals using monotonic timestamps at the synthetic
control peer and at persistence observation: every interval must be 55–65 seconds.
Stored timestamps must advance by exactly 60 seconds, and persistence must be
observed within five seconds of the scheduled boundary. A skipped tick, unavailable
required metric or missed deadline fails acceptance; there is no retry or skip
fallback after the environment gate.

## Bounds, output and evidence

- One built plugin process, one local control fixture and three in-memory fake
  agent states; no additional worker, service, container or VM.
- One 330-second context bounds build, connection and sampling. Four observations
  normally require 180–240 seconds after startup. Cleanup cancels and waits for
  the owned process; the suite's existing timeout remains an outer bound.
- Each host sample reads at most 64 KiB from each of the three fixed kernel files;
  one filesystem-stat call targets the temporary data directory.
- History is the existing 1,613,024-byte ring in a temporary private directory.
  The observer polls only one 160-byte record at 50 ms intervals for at most three
  seconds per observation. Temporary data, executable, settings, token and socket
  are removed by test cleanup. No actual sample is committed or uploaded.
- Success/failure messages contain only fixed invariant names and metric IDs.
  Child stdout/stderr are discarded. No measured resource values, absolute times,
  host names, paths, filesystem labels, thread metadata or tokens appear in public
  output. The published data artifact stays `testdata/synthetic-30m.json`.

The existing non-verbose full-suite job reports package success and elapsed time;
its log may suppress successful per-test messages. Required evidence is the
successful Linux job plus an uncached `plugins/adminmetrics` package result with
elapsed time at least 180 seconds. A short skipped package or `(cached)` result
cannot discharge acceptance. The Mac package is a baseline for the fast tests.
Tie the run to the exact reviewed head H. If the PR checks out GitHub's synthetic
merge C, verify C's tree equals H's tree after reconciling current main, and record
both SHAs. Separately require fresh uncached execution on the actual merge M.
Record the unchanged hosted Linux route/guard with these results. A local skipped result,
compile-only check, Mac result, synthetic dump or earlier head cannot discharge
this criterion. Reviewers must separately inspect the final ready-head and actual
main-merge run, including failure/skip status. Mandatory real-Claude review must
assess this real-instance evidence before merge; source-only approval is not
acceptance. #1240 cannot begin before #1238 is fully merged, verified and closed.
