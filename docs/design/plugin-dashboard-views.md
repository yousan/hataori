# Owner-only plugin dashboard data

Implementation contract for #1239 under #338; coordinated with #1238/#1240.
The implementation includes manifest/grants, central core checks, existing
control-connection requests, read-only dashboard routes and isolated renderer.
Protocol 4.7 includes the runtime messages and new golden snapshots. Independent
reviews and final-head/actual-main CI remain required before completion.
#1204 Phase 4 requires actual runtime/API merge and CI evidence.

## Agreed source-independent time series

SAME206 and the dashboard owner agreed the field names and bounds in
[#1239](https://github.com/yousan/hataori/issues/1239#issuecomment-7338014122).
Core and dashboard own the envelope and rendering; plugin-local collectors,
history and source adapters remain in #1238/#1240. No extra listener is used.

The owner operations are `PluginViews` (effective-grant discovery) and
`PluginView`, taking `{plugin, view, query}`. The daemon requests `plugin_view`
on the plugin's existing token-bound bidirectional connection, with
`{view, query, left}`; `left` is milliseconds remaining, at most 15000.
Neither operation is grantable to a plugin caller. Conversation/no-text and
all existing operation boundaries remain unchanged. No prompt or principal is
sent with a view request.

Query:

```json
{"metric":"cpu_percent","from":1800000000,"to":1800000120,"step":60,"host":"local"}
```

Response (data only; no HTML/script/template/asset URL):

```json
{"metric":"cpu_percent","unit":"percent","series":[{"host":"local","points":[{"at":1800000000,"value":0,"status":"ok"},{"at":1800000060,"value":null,"status":"missing","reason":"sample_missed"},{"at":1800000120,"value":12.5,"status":"ok"}]}],"status":"partial"}
```

- UTC Unix seconds; inclusive endpoints; `0 <= from <= to`, range at most
  seven days, positive integral step and at most 1024 requested grid points.
  Longer ranges require an explicit coarser step (seven days at 600 seconds
  fits). Stored seven-day one-minute history may have 10081 slots; storage
  capacity and query size are separate.
- At most eight distinct hosts, 8192 total points, one MiB encoded response.
  A requested host matches exactly. Host labels are at most 128 UTF-8 bytes;
  units at most 32. Labels are rendered as escaped text, never fetched/executed.
  View-capable token peers also require one JSON object per bounded wire line
  (one MiB plus 64 KiB envelope allowance), before JSON allocation. Multiline
  JSON cannot bypass this bound; peers without view grants are unchanged.
- Points are ordered, unique and exactly on the requested grid. Downsampling
  selects observations at that grid; unaligned or missed samples are gaps.
  Neither source, core nor dashboard interpolates or fills a gap with zero.
  `ok` requires a finite number; `missing`, `unsupported` and `unavailable`
  require null. Overall status is `ok`, `partial`, `unavailable` or `unsupported`.
- Optional reason is a safe code of at most 64 lowercase letters/digits/
  underscores, never a raw upstream error, path, URL or credential.
- Resource metric IDs agreed with #1238: `cpu_percent`, `memory_used_bytes`,
  `memory_total_bytes`, `swap_used_bytes`, `swap_total_bytes`, `disk_used_bytes`,
  `disk_free_bytes`, `load1`, `running_threads`. Core does not hard-code these.
  Builtin resources use `local`; running-thread counts use the separately
  granted Hataori aggregate namespace `hataori`, not every Prometheus host.

## Authority and failure acceptance

Manifest `dashboard_views` declares id, EN/JA title, audience `owner`, and
optional supported metric descriptors. The config must explicitly grant the
exact ID for that plugin; absence grants nothing. Discovery and data go through
the core's central authorization function, including current owner and exact
plugin/view grant checks; refusals are logged without data. Recheck after an
in-flight read prevents a revoked grant or changed owner returning data.

Dashboard discovery/rendering must clear cached data on sign-out, identity or
grant loss. A stopped/crashing/slow plugin becomes unavailable within 15 seconds
without disabling Work, Overview or Settings. The renderer retains no data in
browser storage and runs no plugin-supplied script or markup. Existing dashboard
CSP, listener, session and permission operations remain unchanged.
The two new read paths pass existing native/member route admission and then
reach central core authorization: native owners work; authenticated members
are centrally refused and logged. Discovery stops polling after an authority
refusal until a fresh session/revision, avoiding repeated refusal warnings.
Temporary failures retain retries. Route admission does not grant view access.

## Integration ownership

Only optional plugin tabs immediately after Overview and their panels belong
to this issue. SAME213's Settings/topbar appearance, SAME219's Work/sidebar and
SAME220's Overview row/layout hunks stay with those owners. Generated assets
are rebuilt from this branch only. The released allocation is 4.7 before the
held 5.0/5.1 work; no historical golden is overwritten. Its landing requires
actual main to remain at 4.6. Independent Codex implementation, separate authority/privacy,
real Claude review mandated by #338, full final-head CI and separate actual-main
CI are required before completion. No deployment or host/plugin experiments.
