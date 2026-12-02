# Admin metrics plugin

Implementation work for #1238 under #1204. The historical first-pass, inventory
and revised design remain intact. The maintainer's 2026-12-02 decision authorizes
plugin-local host collection and history; it does not expand the usage/quota
sections or grant access to production resources.

This subtree owns the selectable resource source and builtin collector. Runtime,
dashboard mounting and the public view contract belong to #1239. The
[payload agreement](https://github.com/yousan/hataori/issues/1239#issuecomment-7337991738)
and [exact-grid clarification](https://github.com/yousan/hataori/issues/1239#issuecomment-7338092470)
are coordination evidence, not a merged runtime API. No new listener, private
dashboard path or unmerged runtime operation is introduced here. Prometheus is
the ordered successor #1240; SNMP and quota expansion are excluded.

## Prometheus source contract

This section records the approved Prometheus contract; this source is not
implemented yet. The settings contract adds selectable `source: prometheus`,
with `builtin` remaining the default. Prometheus settings provide a base URL and
a positive request timeout, with optional bearer or basic authentication by
secret reference. Store only the reference in settings; do not put credentials
in the base URL or other settings. The contract requires the source
implementation to keep resolved credentials out of logs, unavailable reasons
and returned data. #1240 does not fix the serialized JSON key names for these
Prometheus options; the implementation will define those keys.
Per-metric query overrides replace only the corresponding default below; an
override does not change other metrics. The configured disk mount point is used
by both default disk queries. A disk query override replaces the complete
default expression and must include any desired mount filter itself.

Defaults use `node_exporter` metrics:

| Resource | Default PromQL | Meaning |
|---|---|---|
| CPU percent | `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))` | Non-idle CPU percent, grouped by `instance`. |
| Memory used | `node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes` | Total minus available memory. |
| Memory total | `node_memory_MemTotal_bytes` | Total memory. |
| Swap used | `node_memory_SwapTotal_bytes - node_memory_SwapFree_bytes` | Total minus free swap. |
| Swap total | `node_memory_SwapTotal_bytes` | Total swap. |
| Disk used | `node_filesystem_size_bytes{mountpoint="<configured mount>"} - node_filesystem_free_bytes{mountpoint="<configured mount>"}` | Filesystem size minus free bytes for the configured mount. |
| Disk free | `node_filesystem_avail_bytes{mountpoint="<configured mount>"}` | Bytes available to an unprivileged process on that mount, matching the builtin `disk_free_bytes` meaning. |
| Load (1 minute) | `node_load1` | One-minute load average; not CPU percent. |

The mount placeholder above is replaced with the configured mount point and
quoted as a PromQL string. Disk used and disk free need not add up to the
filesystem size: reserved blocks can make space available to an unprivileged
process smaller than filesystem free space. `running_threads` remains a hataori
metric and is not queried from Prometheus. Query overrides are per resource
metric; they do not turn Prometheus into a source for thread counts.

The contract specifies range reads from Prometheus with `/api/v1/query_range`
and no local history; Prometheus retention bounds available history. A range
step fits the requested window and point limit. Each `instance` in the query
results becomes a selectable host; the configured queries and credentials
determine which instances are returned. An unreachable server, authentication
failure, empty result or query error is reported as unavailable with a short
safe reason, never as zero. This is the source contract; it does not claim a
live Prometheus service, completed source integration, or parent #1204 is Done.
SNMP remains out of scope.

Unit tests and the public dump use synthetic fixtures and fake clocks. The
separate [Linux acceptance harness](ACCEPTANCE.md) uses real kernel reads and
elapsed time only on the existing authorized ephemeral Linux CI runner. Never
run that harness or collector on production or developer hosts, or on Mac.

## Executable and settings

Build with `go build ./plugins/adminmetrics/cmd/admin-metrics`. Package the
resulting executable with `hataori-plugin.json`; an operator configures its path,
hash and explicit `Threads` grant through the existing plugin mechanism. The
plugin never falls back to an owner connection or scrapes terminals. It answers
only the existing lifecycle requests and sends `Threads` operations over the
token-bound Unix control connection. Unknown daemon requests get `not_supported`.
There is no `plugin_view` handler or dashboard-view manifest declaration yet;
those wait for #1239's actual merged contract and the later integration issue.

Settings are the JSON file supplied by `HATAORI_PLUGIN_SETTINGS`:

```json
{
  "source": "builtin",
  "sampling_interval_seconds": 60,
  "retention_seconds": 604800,
  "data_directory": "/configured/hataori-data"
}
```

This example shows the currently implemented builtin settings. The directory
above is illustrative, not a deployment value. The operator must
identify the actual Hataori data directory; the plugin only calls `statfs` on it,
never reads its files. Source/interval/retention default to builtin/60s/7d.
The data directory is required. Intervals must be whole-minute multiples from
60 to 3600 seconds; retention must be at least one interval and at most 7 days.
For the builtin settings shown here, unknown settings, non-builtin sources and
invalid limits are refused. This bounds sampling and storage even when settings
are untrusted. Prometheus settings are described by the approved contract above;
they are not implemented by this builtin source.

Collection runs inside the separate plugin executable, not the daemon. On each
UTC interval boundary it records one observation set. At the default interval,
accepted samples are taken within 5 seconds of the minute boundary. Late/stalled
ticks remain missing and are never backfilled. This is not a real-time scheduling
guarantee under host failure or overload. Startup's first CPU observation is a
warmup gap; CPU also warms again after a missed interval or a restart. The plugin
stops when its control connection fails and the existing runtime owns restart.
A missing lifecycle grant immediately makes only thread counts unavailable.
Thread reads have a separate one-second budget within the sampling budget;
admission and writes honor that context, and timed-out replies are discarded by
ID without closing the control connection. A failed/partial frame write closes
the failed transport because its framing can no longer be trusted.
A daemon `plugin_stopping` request exits cleanly. Host probes are synchronous:
a kernel-blocked filesystem `statfs` cannot be cancelled by a Go context and may
stall collection/pruning until it returns or the process is stopped. Once it
returns, a late observation is discarded and retention is pruned. The scheduling
tests establish the loop logic, not a bound on kernel/filesystem latency.
Logs use a fixed error message rather than paths, tokens or upstream diagnostics.

## Builtin measurements

| ID | Unit | Existing source/definition in this plugin |
|---|---|---|
| `cpu_percent` | percent | Linux aggregate `/proc/stat` deltas across user/nice/system/idle/iowait/irq/softirq/steal; `100 * (total delta - idle delta - iowait delta) / total delta`. Guest counters are already included and are not added twice. A decreasing counter, zero elapsed counter total, missed interval or malformed input is a gap/error, never zero load. |
| `memory_used_bytes` | bytes | `MemTotal - MemAvailable` from `/proc/meminfo`, converting kB to bytes; not total minus MemFree. |
| `memory_total_bytes` | bytes | `MemTotal`. |
| `swap_used_bytes` | bytes | `SwapTotal - SwapFree`. |
| `swap_total_bytes` | bytes | `SwapTotal`; a reported zero is valid when no swap is configured. |
| `disk_used_bytes` | bytes | `(Blocks - Bfree) * Frsize` (Bsize fallback when Frsize is zero) on the data-directory filesystem. |
| `disk_free_bytes` | bytes | `Bavail * Frsize` (same fallback) on that same filesystem: space available to an unprivileged process. Reserved blocks mean used + available need not equal filesystem total. No path or filesystem label is returned. |
| `load1` | load | First value of `/proc/loadavg`; not normalized and not CPU percent. |
| `running_threads` | threads | Count of rows with state `running` in a successful granted `Threads` response. Includes visible ordinary/supervisor threads; excludes idle/waiting/background-only work. It is not an OS-process count or an instance-wide total. |

Linux host metrics are implemented here. Other platforms, including macOS,
explicitly report each of the eight host metrics as unsupported; grant-based
thread count still works. No core worker probe is reused and #969 stays separate.
Tests compile/run the unsupported stub on non-Linux CI.

Thread identities, titles, paths, scope names and conversation are never persisted
or returned by this resource interface. Historical counts carry only a hash of
the explicit scopes in the authenticated existing `plugin_started` grant. A query
re-reads granted `Threads`; a refusal withholds counts, and a changed grant scope
set yields gaps for old samples. Ordinary thread creation/removal does not erase
history. If any returned thread has non-ready machine availability, the new count
is unavailable; already-observed history under the same grant remains usable.
A successful empty visible list is a genuine zero. The digest is not an authority
token and does not authorize any future UI audience. #1239 owns owner/view
authorization and invalidation; usage/context/quota sections remain unchanged.

## Bounded history and failure behavior

Only builtin writes history: `resource-history-v1/samples.bin` inside the
daemon-provided `HATAORI_PLUGIN_STATE`. The subdirectory/file are 0700/0600.
The fixed ring has 10,081 slots of 160 bytes and a 64-byte header: exactly
**1,613,024 bytes**, including the inclusive 7-day boundary at 60-second cadence.
No side log, journal or unbounded append file is created. Each slot has a CRC;
a torn/corrupt record becomes a missing point. Writes are synced. A persistent
write failure stops collection instead of pretending it was stored.

Startup and each sample prune records strictly older than retention. Downtime
creates absent slots; queries also apply the retention cutoff and reject future
samples. After a backward clock correction, records stay stored but hidden until
time catches up. The retained high-water mark rejects equal/earlier timestamps,
so rollback cannot overwrite observations or fill intervening downtime gaps.
Marks more than retention ahead are ignored for this check, but their occupied
slots are still protected. Refusal resumes when time comes within retention of
such a mark and can last up to the retention period. No clock-fault heuristic
can establish true wall time: an incorrect forward jump beyond retention can
expire earlier history, and far-future records remain timestamped by that clock.
This is not evidence of time comparability across clock faults.
The fixed file does not grow when samples wrap. Pruning only touches recognized
records in this plugin's validated file. Symlinks, hardlinks, foreign files,
unexpected sizes/headers, a nonprivate history directory and a concurrent writer
are refused without truncation. No workspace or unrelated file is removed.
Both the parent and history directory are pinned and their opened identities
checked before child writes. An interrupted initial header write deliberately
fails closed on restart: the plugin cannot distinguish it from unrelated data,
and requires an operator to supply a separate empty state directory. It never
removes or resets that ambiguous file. This trades automatic recovery for data
preservation without temporary-file accumulation.
Changing interval/retention requires a separately provisioned empty plugin state
directory; incompatible existing history is preserved and refused, never reset.

## Source interface and agreed data shape

`Source.Query(context.Context, Request) (Response, error)` is the common boundary.
Builtin implements it now. A future Prometheus or SNMP source supplies the same
metric IDs, units, host-separated series and explicit gaps without a screen
change. A source must validate range/host bounds and return only fixed safe reason
codes, not errors from its backend. It must not register a listener or bypass
the future runtime's permission checks. No metric or quota expansion is implied.

Request:

```json
{"metric":"cpu_percent","from":1800000060,"to":1800001860,"step":60,"host":"local"}
```

`from`/`to` are inclusive UTC Unix seconds. `step` is a positive integer. At most
7 days and 1,024 grid points are accepted; use a larger explicit step for longer
windows (7 days at 600 seconds fits). This query bound is distinct from the
10,081-slot storage bound. An unaligned builtin grid point or a missed sample
is null/missing, never a nearest-sample substitution, interpolation or bucket
average. Values are retained only at exact requested timestamps.

Response fields:

```json
{
  "metric":"cpu_percent", "unit":"percent", "status":"partial",
  "series":[{"host":"local","points":[
    {"at":1800000060,"value":null,"status":"missing","reason":"cpu_warmup"},
    {"at":1800000120,"value":35,"status":"ok"}
  ]}]
}
```

The numbers are synthetic illustrations. Point statuses are `ok`, `missing`,
`unsupported` or `unavailable`; only `ok` has a finite nonnegative number.
Response status is `ok`, `partial`, `unsupported` or `unavailable`. Points are
ordered, unique and on the requested grid. Response reasons and point reasons
are safe fixed codes. Builtin resource series use `local`, not a hostname.
Running-thread series use the separate `hataori` aggregate host and are never
attributed/replicated across physical hosts. Explicit unknown hosts return an
unavailable empty series set. The agreed future multi-host bound is eight hosts,
8,192 points and 1 MiB encoded response; labels ≤128 UTF-8 bytes, units ≤32 bytes,
metric IDs ≤64 ASCII identifier characters, reason codes ≤64 characters. Builtin
returns at most one fixed host and is below these bounds.

## Synthetic evidence and tests

`env -u CI go test -race ./plugins/adminmetrics/...` exercises only injected resource
fixtures, a fake clock, temporary private history files and `net.Pipe` control
traffic. It does not invoke `PlatformHost` on Linux. The Linux-specific synthetic test
instance injects only file-read/statfs boundaries into the same Linux source
assembly, runs 31 scheduled minute boundaries with a fake clock, and compares
all nine resulting series to the attached dump. This verifies source wiring and
60-second scheduling without a real host performance claim. The control test reuses the
checked-in public protocol 4.6 Threads fixture; no real daemon is contacted.

[`testdata/synthetic-30m.json`](testdata/synthetic-30m.json) contains all nine
metrics at 31 minute boundaries spanning exactly 30 minutes. It is generated
by `TestSyntheticThirtyMinuteDump` from synthetic counters/memory/disk/load and
grant-visible thread fixtures. CPU starts missing for warmup, then reports 35%.
No host name, account, credential or production sample is present. The ordinary
test checks the dump byte-for-byte. Intentional regeneration, after inspection:

```sh
env -u CI UPDATE_METRICS_SYNTHETIC=1 go test ./plugins/adminmetrics -run '^TestSyntheticThirtyMinuteDump$'
```

Other checks cover counter resets/missed intervals, total-minus-available memory,
genuine zero vs missing, macOS unsupported behavior, 7 days + 1 hour pruning,
10-minute downtime, exact-grid/range limits, restart/corruption, history path
protection, grant changes/refusals and ordinary thread lifecycle history. Fake time establishes scheduling and
retention logic; this is not production host or real-time performance evidence.
