# Admin metrics plugin: evidence-based inventory

Phase 2 of [#1204](https://github.com/yousan/hataori/issues/1204), child
[#1208](https://github.com/yousan/hataori/issues/1208). Derived from the five
questions in the [first screen design](admin-metrics-plugin-first-pass.md#questions-this-screen-passes-to-the-next-phase).
This is an inventory of existing information and missing capabilities, not a
revised screen, a metric specification or permission to collect data.

## Evidence boundary

Repository baseline: [`d6ed0dc141e10aabaec5cf25e4e709b1d1022e70`](https://github.com/yousan/hataori/commit/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70),
the accepted phase-1 merge. All source references below are pinned to that
revision, whose public control protocol is 4.6. Read-only inspection covered
the control schema/implementation, adapter decoding and existing capture tests,
plugin grants/manifest, worker resource code and dashboard routes. No daemon,
provider, host-resource or production API was called; no configuration or
credentials were read. Existing tests are cited as checked-in evidence, not
claimed as executed in this documentation task or proof of today's providers.

**Available** below means an existing field or observation can be returned by
the named API when reported and authorized. It does not mean that any particular
installation has data. **Unavailable** means no suitable public plugin-facing
surface was found in the examined baseline. **Separate prerequisite** means
existing internal evidence is insufficient, or a new contract/review is needed
before the desired presentation can be supported. These findings do not define
new counts, rates, buckets, thresholds, prices or sampling behavior.

## 1. What information supports the requested subject areas?

### Sessions and work

| Existing information | Availability and evidence | Meaning and limitations for a trend |
|---|---|---|
| `Threads` / `Thread`: `id`, `scope`, `state`, `created`, `updated`, `agent`, `model`, `effort`, `kind`, `turns` | Available within caller visibility. [Thread schema][thread-schema], [core list/summary][core-threads] | Rows describe threads and their current session summary, not a list of resident OS processes or every session ever created. `turns` spans the thread's sessions. `updated` is state-change time, not a universal metric sample time. Models can initially be requested defaults rather than agent-confirmed values. |
| `thread_created`, `state`, `session_replaced`, `turn_started`, `turn_ended` events | Available as permitted stored events through `Events` / `ThreadEvents`. [Creation][lifecycle], [state][state-event], [turn start][turn-start], [turn end][turn-end], [replacement][replacement], [history][history] | Session/turn IDs and transitions are ingredients for examining recorded activity. They are not an existing "active sessions over time" series. A derived count needs an explicit population, initial state and treatment of replacements, sleeping, failures, background work and unavailable machines; none is chosen here. |
| `background` and `turn_ended.outcome` | Available when reported; [turn contract][turn-end] | Background tasks may continue after a completed turn; after failure the count may be an estimate. A turn end is not necessarily completion of all work. No task-success or utilization metric follows automatically. |
| `machine`, `placement_pending`, `availability`, `last_known_state` / `last_known_at` | Available as optional fields, plus scoped availability/placement events. [Machine fields][machine-schema], [summary implementation][core-threads] | These qualify recorded work status. An unavailable machine's last-known state is not current running-state evidence; absence from an older/unreporting path is not healthy. Machine keys are not CPU or memory samples. |

The manually started sessions reported by the agent-in-a-window integration are
a different surface (`ReportedSession` under host terminals). They include
directory/window metadata, are not an all-process census, and `HostTerminals`
is in the plugin grant's **never** list. They are not a fallback source for this
plugin. [Reported-session schema][reported-session], [plugin restrictions][grants].

### Quota, token use and context

| Existing information | Availability and evidence | Meaning and limitations for a trend |
|---|---|---|
| `ThreadInfo.tokens.turn` / `.today` | Available after usage has been reported. [Token contract][tokens], [accounting code][accounting], [regressions][usage-tests] | Existing accounting sums input, output, cache reads and cache writes. `turn` is the highest total of the last turn that reported; `today` receives only increases over each turn's previous high-water total, on the report's day in the daemon's local timezone. Decreasing reports add nothing; the summary returns zero for `today` when the stored day differs from the current daemon-local day. [Summary code][core-threads]. These are neither lifetime totals nor arbitrary-range buckets. |
| `usage` event: `session`, optional `turn`, `model`, `input`, `output`, `cache_read`, `cache_write` | Available when an adapter reports usage and the caller may read that event kind. [Usage event][usage-event], [adapter evidence below](#adapter-evidence-and-its-limits) | Counts are cumulative within the named turn, not per-event increments. Summing successive events would double-count. Late reports may name an already ended turn; a report without `turn` contributes no thread token total. Model/provider token accounting is not interchangeable billing or comparable work output. |
| `context.used` / `.size`, `usage.context_used` / `.context_size` | Available only when reported; [context/token schema][tokens], [accounting][accounting] | Last observed context use in tokens, not account quota, host memory or a guaranteed fresh sample. Missing context is not zero use. Different models/windows do not establish comparable utilization or cost. |
| `Limits`: registered `agent`, conservative `at`, `every`, retained `windows` (`name`, percent `used`, optional `minutes`, `resets`) | Available for agents that reported. [Limits contract][limits], [window schema][limit-schema], [selection code][limit-selection] | Public output includes only local-machine observations, selecting the configuration-directory view by latest report receipt per agent; reports from other machines are not exposed. It has no public machine, directory or stable account dimension. It is not a sum across installations, not scoped per thread, and not evidence of usage caused only by Hataori. |
| Quota history, all-account/all-machine quota breakdown, monetary spend | Unavailable through the examined public operations/types. [Limits][limits], [public operations][operations] | `Limits` writes no control event and exposes a merged observation, not an observation-history query. It has no pricing or currency fields. A historical/account-attributed series needs a separate contract; repeated reads cannot reconstruct pre-existing history or distinguish every account switch. No collection or billing formula is proposed. |

The quota windows are merged independently within the daemon-bound
machine/agent/configuration-directory key. Omission, even an empty report, does
not remove a window. For potentially cached reports, unchanged values do not
renew their observation age. The public `at` is the oldest retained window
observation and `every` is the shortest retained expected interval; this is
conservative age, not the provider's fetch timestamp or a plugin polling
schedule. A never-populated set has distinct receipt-based fallback semantics.
Later reset evidence and genuine decreases are handled by the existing merge
rules. The private per-session provenance is not a public historical-series
API. [Observation contract][observations], [storage path][limit-storage].

The repository also has supervisor budgets. Their token weighting differs from
the dashboard token total; they must not be silently substituted for provider
quota or ordinary usage. No supervisor-budget card or new budget calculation is
selected in this inventory. [Existing budget contract][budget].

### Adapter evidence and its limits

- The Codex adapter consumes `thread/tokenUsage/updated` data into turn-relative
  usage, subtracting cached input from the input component because the upstream
  input total includes it. It reads `account/rateLimits/read`, including after
  the update notification. The existing `TestCapturedUsageAndLimits` replays the
  checked-in 0.163.0 usage capture; `TestDecodeRateLimitsRead` and the reset test
  use the prior research captures. This establishes the repository's decoder
  assumptions, not a promise about other versions/accounts. [Decoder][codex-usage],
  [capture replay][codex-test], [limit replay][codex-limit-test].
- The Claude Code adapter's usage tests replay checked-in 2.1.327 transcript and
  hook captures; that capture has no context window, and the test requires it
  to remain absent. The 2.1.330 capture supports the late-usage path documented
  by the protocol. Quota windows come from status-line `rate_limits`, marked
  potentially cached; missing window percentages are omitted. Existing
  per-window tests include explicit scenario mutations of captures, not new
  provider evidence. [Usage replay][claude-test], [late-usage replay][claude-late],
  [quota decoder][claude-limits], [age scenarios][age-tests].

### Host CPU, memory and related resource information

| Information | Availability and evidence | Boundary |
|---|---|---|
| Host CPU utilization percentage or per-process CPU/RSS series | Unavailable in the examined control API, event schema and dashboard routes. [Operations][operations], [event schema][events-schema], [routes][routes] | Do not reinterpret `HostView` as host statistics: it is a terminal screen/cursor and plugins cannot call it. No collector or terminal scraping is authorized. |
| Free memory, normalized load and free disk | Internal observations exist, but require a separate public API/authority prerequisite for this plugin. Worker `Telemetry` has `observed_ms`, `valid_ms`, `known`, `memory_free`, `disk_free`, `load`. [Worker schema][worker-schema], [resource implementation][resources] | This belongs to worker health/admission, not the plugin's control protocol. An internal struct or worker protocol capability is not a grant to read it from a plugin. No retained resource-history query is exposed by the examined public surface. |
| Linux resource observation | Implemented internally; [Linux source][linux-resources] | Memory is free RAM times the kernel unit, explicitly excluding reclaimable cache as capacity. Load is the first kernel load average normalized by CPU count, not CPU utilization percent. Disk is available filesystem blocks times block size for the selected root. These existing meanings must not be relabeled "used memory", "CPU %" or an inventory of every filesystem. |
| macOS resource observation | Unavailable in the current implementation: `memoryLoad` returns `ENOTSUP`. [macOS source][mac-resources] | The code explicitly retains the separate [#969](https://github.com/yousan/hataori/issues/969) real user-session/resource conformance gate. No cross-platform resource capability is established by Linux source or a successful cross-build. |

The internal resource code returns an unknown observation on read failure;
`FreshTelemetry` rejects unknown, invalid, future or expired observations for
capacity decisions. Its existing validity interval is an admission constraint,
not an approved dashboard refresh rate. Inspecting this source did not execute
the probes. [Resource code][resources], [freshness validator][worker-freshness].

## 2. Which placeholders lack support, and are other areas justified?

These are inputs to the later design, not a replacement layout or card list:

- Session-state and token observations have API evidence, but a fixed pair of
  cards per subject and an "active sessions" definition have no corresponding
  contract. Keep those decisions unresolved; a historical workload series
  requires the derivation decisions identified above.
- The current evidence cannot support a quota trend/history control, an
  all-account quota total, a CPU-percent card or a public memory-history card.
  A later design must omit such promises or explicitly depend on separate
  capabilities. It must not turn missing information into zero-valued charts.
- `Clients` reports `connected` and `since` for clients owning a caller-visible
  scope; a client with no report has no entry. This and machine availability
  could explain context, but neither supplies resource use, service-wide
  uptime or a connection-history series. They are evidence-backed candidates
  for consideration, not additional selected metrics. [Clients contract][clients].
- Expansion, focus return and a readable equivalent remain presentation goals.
  Their existence does not supply finer-grained data or authorize a drill-down
  to otherwise hidden sessions, accounts or hosts.

## 3. What time range, freshness and chart relationships are supported?

`Events(after)` replays stored events and follows new ones; `caught_up` marks the
end of the initial stored set. `ThreadEvents(before, limit)` pages backwards by
position, at most 100 events per page. Event positions are unique/increasing in
the instance, and timestamps are recorded event times. These APIs do not expose
time-range aggregation, buckets, a shared sample cadence or a guaranteed
history window. [History contract][history], [stream][stream], [event envelope][event-envelope].

Recorded state/usage history is available within granted scopes/kinds. Deriving
a series requires treatment of initial state, partial visibility, event identity,
late cumulative usage, timezone/day boundaries and missing reports. Event time
is not proof of a synchronized provider measurement time. `ThreadInfo.updated`
cannot stand in for the age of its quota, context or token observations. A
current snapshot cannot establish past values that were never recorded.

`Limits` is different: it exposes merged latest observations, no corresponding
control events or public per-window history/identity. Host resources are a third,
internal observation domain. A common range selector cannot make these domains
equally historical, fresh or comparable. No range defaults, refresh timer,
interpolation, sampling/storage plan or retention period is selected here.
Public event replay is not an indefinite retention or future plugin-cache
privacy promise. Any new persisted observations need their own approved
collection, identity, retention, revocation and access contract first.

## 4. What authority and privacy decisions remain?

Current API authorization is evidence, not permission for a future UI audience:

| Established boundary | Consequence / unresolved decision |
|---|---|
| A plugin caller combines manifest-requested operations, event kinds and conversation access narrowed by config grants with operator-configured scopes. [Grant implementation][grants] | No manifest or deployment grant is chosen here. A backend plugin identity does not establish which signed-in people may see its results; the future delivery boundary must not broaden either identity's authority. |
| Thread/event reads apply scope/person visibility; events additionally apply event-kind limits. Summary fields remain available independently of an event-kind filter. [Core reads][core-threads], [event filtering][event-filter], [plugin contract][plugin-doc] | A visible subset is not the whole instance. Do not infer hidden counts, recover withheld history or promise that an event-kind restriction also restricts every summary. Aggregation across scopes/accounts needs separate audience and disclosure review. |
| Without `conversation`, text fields are stripped, but identifiers, links, repository/actor metadata and non-text observations can remain. [Text schema][events-schema], [plugin contract][plugin-doc] | "No conversation" is not anonymization. Labels, small aggregates, cache keys, retention and exports can reveal activity or identity. No privacy guarantee or export is approved here. |
| `Limits` requires read authority (and named `Limits` permission for a limited caller), but no scope; it reflects account usage. [Implementation][limit-selection], [permission regression][limits-test] | A permitted thread scope does not make quota scope-specific. Shared-provider account activity may include unrelated work. Intended admin audience and account-data disclosure need explicit review; do not partition or sum it by thread. |
| Out-of-scope reads may look like nonexistent data. Errors include `forbidden`, `not_found` and `not_supported`. [Error contract][errors], [filter implementation][scope-filter] | A missing field/empty result is not enough to classify restricted, unsupported, never reported, zero or healthy. Any future explanation must use authorized evidence and must not reveal hidden existence. |
| Plugin token checks are not OS confinement. [Plugin security boundary][plugin-doc] | Do not use access to the daemon user's files as a telemetry shortcut or claim a separate process protects data. This inventory reads repository files only. |

Dashboard routes delegate to the signed-in session's control caller. That is an
existing boundary, not a plugin bridge. A future plugin view needs an explicit
relationship between that caller, the plugin caller and any stored observations,
including revocation and identity changes. [Dashboard routes][routes].

## 5. What runtime/API prerequisite is actually present or missing?

The original runtime is already represented in baseline source: separate plugin
programs, manifest/config grants, control-socket calls/events and hooks.
[#338](https://github.com/yousan/hataori/issues/338) is still open; its original
#347–#354 children were closed at the handoff check. Their status and existing
runtime code do **not** establish an admin-screen extension capability.

The manifest's accepted keys include operations, events, hooks and settings
schema, with no UI mount registration. The public operations/event schema and
dashboard route table examined above have no plugin-view/metrics bridge.
`Server.Handle` is an in-process Go route-registration method, not an API
available to a separate plugin program. [Manifest][manifest], [routes][routes],
[server method][server-handle]. This is a bounded negative finding about the
examined surfaces, not a claim that plugins cannot ever provide a UI.

| Prerequisite or coordination | Status and responsible scope |
|---|---|
| Admin plugin mounting and authorized data delivery | Missing in the examined public contract. Coordinate a concrete prerequisite under the #338 runtime/API owner, with the #1167 dashboard owner for integration hunks. No issue/PR or merge SHA proving this capability was found; implementation gate remains unsatisfied. Do not treat the phase-1 merge or #338's original child closures as that proof. |
| Resource exposure/history, or quota identity/history, if retained in the later design | Separate API/authority/data-contract work is required; owned through the runtime/API boundary, with worker owners for resource evidence. This inventory creates none of those issues and selects no telemetry implementation. |
| macOS resource conformance | Existing #969, group `machine-macos`, remains open and is not claimed here. Its operator/platform evidence is outside this inventory. |
| Dashboard machine presentation and private-thread rules | #968 / PR #1108 and #873 / PR #1196 are open, separately owned work at this check. Unmerged proposals are not baseline capability or privacy evidence; recheck their actual merged contracts at any later handoff. |
| Existing Work / Overview / Settings | #1170 / PR #1178 remains completed; #1167 retains its rollout/actual-screen scope and owner. This inventory changes neither navigation nor settings. |

The handoff checked #1204 claims, #338, #1167/#1170, the relevant dependency
issues, open metrics/telemetry searches and all 33 open PR file sets on
2026-12-01. No live owner claimed this inventory path; no other owner's hunks
are edited. Runtime gaps block a future implementation, not completion of this
evidence document. Resolving them is not authorized by phase 2.

## Completion and next handoff

This child changes only this inventory. Acceptance requires independent Codex
review, separate privacy/authority review, the governing Claude review for a
Codex-authored plugin PR ([#338](https://github.com/yousan/hataori/issues/338),
"How the work is organised"), applicable green final-head checks, own-only diff
against current main, ordinary merge, separate green actual-main checks under the docs-only policy and issue
closure. Skipped runtime checks are not executed runtime evidence.

The same owning worker remains responsible for the #1204 sequence. Keep the tracker open and
stop after phase 2. Do not create or start children 3 or 4 here. A later revised
design waits for this child's accepted merge; implementation waits for that
revised design and the concrete relevant #338 runtime/API prerequisite merge,
identified by issue/PR and actual merge SHA. Re-read operating instructions and
recheck current ownership, contracts and gates at each handoff. No production,
credential, host/config, telemetry, deployment, release/tag or paid-fallback
action is authorized by this inventory.

[thread-schema]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-threadinfo
[core-threads]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/core.go#L857-L1035
[lifecycle]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-thread_created
[replacement]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-session_replaced
[history]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#operation-threadevents
[machine-schema]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-machineavailability
[reported-session]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-reportedsession
[tokens]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-context
[accounting]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/session/machine.go#L255-L296
[usage-tests]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/usage_test.go
[usage-event]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-usage
[limits]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#operation-limits
[limit-schema]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-agentlimits
[limit-selection]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/core.go#L2220-L2255
[operations]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/plugin/plugin.go#L43-L72
[observations]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/design/limit-observations.md
[limit-storage]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/session/limits.go
[budget]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/configuration.md#scopessupervisor
[codex-usage]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/codex/usage.go
[codex-test]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/codex/usage_test.go
[codex-limit-test]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/codex/limits_test.go
[claude-test]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/claudecode/usage_test.go
[claude-late]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/claudecode/usage_test.go#L278
[claude-limits]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/claudecode/statusline.go#L235-L279
[age-tests]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/agent/claudecode/window_age_test.go
[worker-schema]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/workerproto/bodies.go#L100-L116
[resources]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/worker/resources.go
[linux-resources]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/worker/resources_linux.go
[mac-resources]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/worker/resources_darwin.go
[worker-freshness]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/workerproto/bodies.go#L593-L603
[clients]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#operation-clients
[stream]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#operation-events
[event-envelope]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#type-event
[grants]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/plugin/plugin.go
[event-filter]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/core.go#L3008-L3080
[events-schema]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/control/events.go
[plugin-doc]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/plugins.md#what-a-plugins-connection-may-do
[limits-test]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/limits_test.go#L55-L65
[errors]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#error-codes
[scope-filter]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/core/core.go#L708-L750
[routes]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/dashboard/api.go#L16-L125
[manifest]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/plugin/manifest.go#L26-L64
[server-handle]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/internal/dashboard/server.go#L560-L562
[state-event]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-state
[turn-start]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-turn_started
[turn-end]: https://github.com/yousan/hataori/blob/d6ed0dc141e10aabaec5cf25e4e709b1d1022e70/docs/protocol.md#event-turn_ended
