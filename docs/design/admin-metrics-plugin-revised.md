# Admin metrics plugin: revised screen design

Phase 3 of [#1204](https://github.com/yousan/hataori/issues/1204), child
[#1210](https://github.com/yousan/hataori/issues/1210). This document revises the
[first screen design][first] using the accepted [inventory][inventory]. It is
a screen/interaction specification, not an implemented plugin or a grant.
The earlier documents remain the historical design and evidence records.

## Decision and evidence boundary

Use **Resource observations** as the proposed destination title. Replace the
generic trend grid with readable reported observations and explicit limitations.
The desired time-series product remains an aim of #1204; the examined APIs do
not support delivering all of it. Do not present this reduced design as a
completed time-series implementation.

Design baseline: phase-2 merge `ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d`.
It differs from the inventory's source baseline `d6ed0dc1` only by that inventory
document. Its pinned source evidence therefore still applies. No production
data, provider requests or host probes were used. The proposal below is
conditional on an approved plugin mount and authorized delivery contract;
neither exists in the examined public surface. No new navigation entry is
shippable merely because this design is accepted. [Inventory §5][runtime].

### What changes from the first pass

| First-pass element | Revised decision | Evidence and reason |
|---|---|---|
| Resource trends title, paired generic trend cards | Resource observations; three subject sections with different content | [Inventory §1][subjects]: thread summaries, quota observations and internal resources are different evidence domains, not a fixed set of comparable metrics. |
| Shared time-range control and chart frames | Remove both, including disabled range presets and empty axes | [Inventory §3][time]: no shared history window, cadence or time-range aggregation; quota has no event/history API and resources are internal. |
| Sessions trends | A read-only list of permitted threads with reported usage/context and a detail view | [Sessions evidence][subjects]: threads are not OS processes or a census of all sessions. Do not create an active-session total, utilization rate or historical count. |
| Quota / token usage in one chart group | Tokens/context stay with their thread; quota is a separately gated section | [Quota evidence][quota] and [authority][authority]: account quota is not scope/thread usage; token totals do not establish cost or comparable work. |
| Host CPU / memory chart cards | A nonnumeric capability note, only when its generic wording is approved for the audience | [Resource evidence][resources]: no public CPU/memory series; internal normalized load is not CPU percent, and free memory is not used memory. |
| Expand and return | Retain as Details and Back to observations for the same permitted record | [Inventory §2][placeholders]: enlargement adds neither data nor permission. No terminal/account management drill-down. |
| Other useful metrics | Do not add Clients, uptime, supervisor-budget or machine resource cards | [Inventory §2][placeholders]: these do not establish resource use or comparable history. Optional machine availability may qualify a thread's reported state, without a separate metric. |

## Conditional wide-screen composition

Every brace-delimited item below is a field slot, never fabricated data. Square
brackets mark design annotations except for the named Details control. This wireframe
shows the composition **only after** audience, field visibility and integration
gates have been satisfied. It does not describe an accessible screen today.

```text
+-----------------------------------------------------------------------+
| < Back to previous view                      Resource observations     |
| Reported information. Values may describe different observation times. |
|                                                                       |
| Sessions and reported usage                                            |
| Only information available to this view is shown.                      |
| +-------------------------------------------------------------------+ |
| | Thread {permitted identifier}                       [Details]       | |
| | Recorded state: {state}  [optional availability qualification]      | |
| | Tokens in last reported turn: {turn tokens}                         | |
| | Tokens reported today: {today tokens}                               | |
| | Context last reported: {used tokens} of {size tokens}                | |
| | [Explanation beside each field; missing values use neutral text]    | |
| +-------------------------------------------------------------------+ |
| [Further permitted thread rows; no total, ranking or trend graph]      |
|                                                                       |
| Reported quota [separate audience/authority gate]                       |
| {Registered agent label}                                               |
| {Reported window label}   Used: {reported percent}%                     |
| Conservative observation time: {time with timezone}                    |
| [Older-observation label when required; optional window length/reset]  |
| Account observation; may include activity outside Hataori.              |
| History and account attribution are not available in this view.         |
|                                                                       |
| Host CPU and memory [generic capability note only if safe to disclose] |
| Host resource observations are not available in this view.              |
+-----------------------------------------------------------------------+
```

Use one reading column, with label/value pairs using the available width.
Keep the three sections visually distinct; no common axis, synchronized cursor,
comparison badge, status color scale or page-wide "as of" time. The sections
are not three equally available cards. An unapproved quota section or host note
is omitted entirely, including its heading; the wireframe is not an instruction
to render denied categories. This omission rule grants no new ability to detect
hidden resources. [Authority and safe absence][authority].

### Sessions and reported usage

Each row stands for a permitted thread, not a live process. Use an already
authorized identifier with no conversation title, repository path, actor label,
external link or hidden-thread count added by this design. Identity disclosure
still requires review even without message text. Recorded state must carry any
authorized availability/last-known qualification; if the future delivery cannot
preserve that distinction, omit the state instead of implying the session runs.
No state-change time is repurposed as token/context freshness.

Show `tokens.turn` and `tokens.today` only with the source meanings in the
inventory. The adjacent explanation for the first is "Highest token total of
the last turn that reported usage." For today: "Reported increases counted for
the daemon's local day; not a billing total." Do not relabel them as session
lifetime totals, sum per-event cumulative reports or derive a cross-thread
total. A returned zero is displayable as that reported value; missing values
are not zero. The read-time day reset does not prove no work occurred.
[Accounting evidence][quota].

Context uses plain `used of size` token text, when both are reported. It is a
last observation, not current memory use, quota or a cross-model comparison.
Do not derive a percentage, cost or threshold. Absent observations use the
neutral state described below. Per-thread explanations remain visible in a
compact row; Details gives them more room rather than hiding essential caveats.

### Reported quota

This section requires its own explicit audience and disclosure decision before
any label, window or value appears. A user's permitted threads or a backend
plugin's `Limits` grant do not establish that decision. Do not offer a scope,
thread, account or machine selector that implies quota can be partitioned by it.
[Limits and authority][authority].

Once that gate is satisfied, group returned windows under their registered agent
label, without inventing an account name. Show the reported used percent as
text, no red/green health meaning. A reported window length or reset timestamp
can be shown only when present; label the latter "Reported reset time", include
an explicit timezone and never turn it into a promised countdown. No refresh
button, polling interval, live badge, collection schedule or retention choice
is specified. Missing windows are not filled with zero or inferred from names.

The adjacent explanation must say these are local-machine observations, not an
all-machine/account total; window reports can persist after omission. Whenever
quota values are shown, display `at` with an explicit timezone and the label
"Conservative observation time". Explain its oldest-retained-window meaning and
the never-populated fallback. It is neither a provider-fetch time nor proof
every window was observed then. A set older than `every` seconds must also say
"Older observation; not current"; being within that interval does not earn a
fresh/live badge. This follows the existing [AgentLimits contract][limits-contract],
not a new polling rule. If the timestamp, age treatment or safe disclosure
cannot be established, withhold the affected quota values and use neutral
unavailable text instead of timeless percentages. Do not show `every` as an
update promise. No trend, history navigation or remaining-budget calculation
is introduced. [Quota selection and age evidence][quota], [time limits][time].

### Host CPU and memory

Keep the request visible in the design through the generic capability note,
not a chart with zero values or a loading skeleton. Its text names no host,
platform, hidden inventory or reason for an individual machine's absence.
Do not show a host picker, "CPU %", "used memory", RSS, disk capacity, normalized
load or a platform support matrix in this view. Internal worker observations
and #969 conformance are not public plugin data. The note can be omitted if the
audience contract cannot safely disclose even this generic capability status.
Future real values require a new reviewed data/authority contract and a design
amendment; this space does not pre-approve a collector. [Resource evidence][resources].

## Detail, return and narrow-screen interaction

```text
+----------------------------------------------+
| < Back to observations                       |
| Thread {same permitted identifier}            |
| Recorded state: {same qualified state}        |
| Reported usage                               |
| Tokens in last reported turn: {value}         |
| Highest total of the last turn that reported. |
| Tokens reported today: {value}                |
| [Same accounting limitation, wrapped]         |
| Context last reported: {used} of {size}        |
| [Same meaning/availability explanation]        |
+----------------------------------------------+
```

Details expands the same row inside the proposed plugin view. It shows no new
events, conversation, hidden scope, account, terminal or management operation.
Do not use event replay to invent a chart in this view. Position-based history
could support separate future design work after its population/derivation and
disclosure decisions, but it is not selected here. [History limits][time].

Move focus to the detail heading. Back returns focus and scroll to the same row
within the same authorized view; if the row is no longer available, focus the
section heading and show no stale detail. Returning to the surrounding app is
the first-pass navigation goal; the #1167 owner and future mount contract decide
the actual entry/return integration. No cross-visit or cross-identity view-state
persistence is specified.

On narrow screens, stack each row's labels, values, explanations and Details
control in that order. Stack quota windows below their agent heading. Let long
identifiers, window labels and translated text wrap; avoid fixed-height cards
and horizontal page scrolling. Use semantic headings, label/value relationships,
native button activation and visible focus. Keyboard reading order matches
visual order; no hover-only caveat, color-only meaning or chart gesture is needed.
Plain values and explanations are the primary readable representation.

```text
+-----------------------------------+
| < Back                            |
| Resource observations             |
| [Observation-time limitation]     |
| Sessions and reported usage       |
| Thread {permitted identifier}     |
| Recorded state: {qualified state} |
| Last reported turn tokens: {value}|
| [Accounting explanation]          |
| Today's reported tokens: {value}  |
| [Daemon-local-day explanation]    |
| Context: {used} of {size}          |
| [Last-observation explanation]    |
| [Details]                         |
| [More permitted rows]             |
| [Quota section only if approved]  |
| [Host note only if approved]      |
+-----------------------------------+
```

Shortened labels above are diagram abbreviations; the actual narrow view uses
the same labels and complete caveats as the wide view, wrapping as needed.

## Availability and authority interaction rules

| Situation supported by authorized evidence | Proposed behavior |
|---|---|
| A permitted row has an absent optional observation | Use "Not available in this view" for that field. Preserve any other permitted fields; do not infer zero, health, support or freshness. |
| The permitted list is empty | Use "No information to show in this view." No hidden counts, names, or claim that there are no sessions in the instance. |
| A section has no approved audience/delivery contract | Do not expose its heading, labels, values or reason-specific explanation. No "restricted account" row or unlock action. |
| An authorized read fails or access becomes uncertain | Remove the affected values from the visible view; use a neutral unavailable explanation. No retained detail, export or fallback to broader plugin authority. |
| Identity changes, access is revoked, or sign-in ends | The future delivery contract must establish invalidation before old data can be rendered again. Require that contract before implementation; this document claims no existing cache/revocation mechanism. |

These are requirements for the future delivery design, not implementations or
proof that every condition is currently distinguishable. Reason-specific copy
is allowed only if its disclosure is separately justified. `not_found`, empty
results or an omitted field cannot establish a hidden resource's existence or
tell restricted from unsupported. No export, sharing, preference editor, access
request flow or durable plugin storage is designed. "No conversation" is not
anonymization, and a separate plugin process is not OS confinement.
[Inventory authority findings][authority].

## Bounded handoff and completion

| Unresolved area | Responsible boundary and evidence needed before implementation |
|---|---|
| Entry, mount and return path | #338 runtime/API owner with #1167 dashboard owner: a concrete public plugin-view integration contract and its merged issue/PR/SHA. Inventory §5 locates the gaps at `internal/plugin/manifest.go`, public operations and `internal/dashboard/api.go`; `Server.Handle` is not a separate-process plugin API. No edits to those hunks here. |
| Delivery and audience | Same runtime/API and dashboard authority owners: relationship of signed-in caller and plugin caller, allowed fields, failure behavior, identity change/revocation and any storage lifetime. Quota disclosure must be decided separately from thread visibility. No manifest/config grant is selected. |
| Host resources or historical charts, if later pursued | Runtime/API owner with worker owners: public meaning, availability, identity, authority and history contracts; #969 remains with `machine-macos`. Source internals are not completion evidence. This design selects neither collector nor retention. |
| Existing dashboard and adjacent work | #1170 / PR #1178 remains complete; #1167 rollout/actual-screen work stays separately owned. #968 / PR #1108 machine presentation and #873 / PR #1196 authority changes were open at this handoff and are not merged evidence for this design. |

The handoff rechecked #1204/#1205/#1208/#1209, #338/#1167/#1170, issue claims and
all 33 other open PR file sets on 2026-12-01. No overlap exists with this new
document or the earlier metrics documents. The same owning worker continues
the sequence; existing owners are preserved. No prerequisite issue or Phase 4
child is created here. Missing runtime/delivery contracts block implementation,
not acceptance of this bounded revised design. [Inventory prerequisite record][runtime].

Done requires independent Codex deliverable review, separate privacy/authority
review and the governing Claude review for a Codex-authored PR under #338,
all on the final head; applicable green final-head checks on the ready PR; an own-only diff
against current main; ordinary merge; separate green actual-main checks under
the [docs policy](ci-policy.md); and child closure. Allowlisted runtime skips are
not executed runtime validation. Keep #1204 open and stop after Phase 3.
Phase 4 must not be created or started by this assignment. A later authorized
handoff must explicitly reread operating rules and recheck ownership, this
child's completion and the actual relevant #338 prerequisite merge evidence.
No deployment, release/tag, host/config/credential/production access, telemetry,
runtime/API change or paid fallback is authorized.

[first]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-first-pass.md
[inventory]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md
[subjects]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#1-what-information-supports-the-requested-subject-areas
[quota]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#quota-token-use-and-context
[resources]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#host-cpu-memory-and-related-resource-information
[placeholders]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#2-which-placeholders-lack-support-and-are-other-areas-justified
[time]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#3-what-time-range-freshness-and-chart-relationships-are-supported
[authority]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#4-what-authority-and-privacy-decisions-remain
[runtime]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/design/admin-metrics-plugin-inventory.md#5-what-runtimeapi-prerequisite-is-actually-present-or-missing
[limits-contract]: https://github.com/yousan/hataori/blob/ccfddc2d8f168b3549f5cf0cfc21d8c18d86ea5d/docs/protocol.md#type-agentlimits
