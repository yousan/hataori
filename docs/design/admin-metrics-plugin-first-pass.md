# Admin metrics plugin: first screen design

Status: preliminary screen/interaction proposal for [#1205](https://github.com/yousan/hataori/issues/1205),
phase 1 of [#1204](https://github.com/yousan/hataori/issues/1204).
This document is a design artifact, not a working screen or a metric inventory.

## Purpose and boundary

Give an administrator a place to scan resource trends and inspect one chart
without losing their place. Reserve room for sessions, quota/token usage and
host CPU/memory. Those are requested subject areas, not selected measurements;
their grouping, number of cards and eventual labels are provisional.

The existing Work / Overview / Settings experience belongs to
[#1167](https://github.com/yousan/hataori/issues/1167) and
[#1170](https://github.com/yousan/hataori/issues/1170). This proposal adds no
navigation code and changes none of those screens. A future entry named
**Resource trends** could sit within the admin experience and open a dedicated
plugin view. Its exact placement and mounting capability remain unresolved.
The view must be distinguishable from editable Settings and from the current
work Overview. Returning to the surrounding application should preserve the
user's prior view; this is an interaction goal, not an integration contract.

The general runtime and API belong to
[#338](https://github.com/yousan/hataori/issues/338). No dashboard extension
API, data source, collection mechanism or telemetry implementation is specified
here. The word **admin** describes the intended audience, not a grant or a new
role definition. Entry visibility and data authorization require later review.

## Wide-screen composition

The wireframe uses empty chart frames. All trend cards are generic placeholders;
there are no sample values, fabricated curves, thresholds or health colors.
The repeated two-card rows show layout capacity, not a metric count requirement.
Bracketed text is design annotation, not proposed production copy.

```text
+------------------------------------------------------------------------+
| < Back to previous view                 Resource trends                |
| Preliminary design: generic placeholders only                          |
|                                                                        |
| [Room for time-range control: choices and defaults undecided]          |
| [Room for explanatory context: content depends on later evidence]      |
|                                                                        |
| Sessions [provisional subject area]                                    |
| +--------------------------------+ +--------------------------------+  |
| | Generic trend placeholder      | | Generic trend placeholder      |  |
| | [empty chart frame]            | | [empty chart frame]            |  |
| | [explanation space]  [Expand]  | | [explanation space]  [Expand]  |  |
| +--------------------------------+ +--------------------------------+  |
|                                                                        |
| Quota / token usage [provisional subject area]                         |
| +--------------------------------+ +--------------------------------+  |
| | Generic trend placeholder      | | Generic trend placeholder      |  |
| | [empty chart frame]            | | [empty chart frame]            |  |
| | [explanation space]  [Expand]  | | [explanation space]  [Expand]  |  |
| +--------------------------------+ +--------------------------------+  |
|                                                                        |
| Host CPU / memory [provisional subject area]                           |
| +--------------------------------+ +--------------------------------+  |
| | Generic trend placeholder      | | Generic trend placeholder      |  |
| | [empty chart frame]            | | [empty chart frame]            |  |
| | [explanation space]  [Expand]  | | [explanation space]  [Expand]  |  |
| +--------------------------------+ +--------------------------------+  |
+------------------------------------------------------------------------+
```

Use a compact heading and one shared control area above the groups. Keep group
headings in ordinary document flow so the page remains easy to scan. Additional
useful subject areas may be considered after the inventory; this first pass
does not select them. Do not add an empty "other metrics" section to fill space.

## Card and expanded view

A generic card reserves space for a heading, chart, short explanation and an
explicit **Expand** control. The chart frame deliberately has no axis labels,
units, time ticks, legend entries, headline value or comparison badge. Which of
those elements is meaningful is a question for the inventory and revised design.

Expansion replaces the grid inside the plugin view with one wider card and a
**Back to trends** control, moving focus to the expanded view's heading.
It is not a link to a session, account, host terminal
or management action. Returning restores the grid's scroll position and focus
to the originating Expand control. Expansion does not imply a more detailed
data source or additional permission.

```text
+------------------------------------------------------------------------+
| < Back to trends                     Generic trend placeholder         |
| [Time-range-control space, consistent with the grid if supported]      |
|                                                                        |
| +-------------------------------------------------------------------+  |
| |                                                                   |  |
| |                 Empty expanded chart frame                        |  |
| |                 Generic placeholder only                          |  |
| |                                                                   |  |
| +-------------------------------------------------------------------+  |
| [Room for a readable equivalent of chart information]                  |
| [Room for explanation / limitations established by later evidence]     |
+------------------------------------------------------------------------+
```

The expansion is a reading interaction. This design includes no export,
sharing, configuration editor, permission editor or resource-management control.

## Interaction and presentation intent

| Moment | First-pass screen behavior | Decision left open |
|---|---|---|
| Open the proposed destination | Show the title, shared control space and subject groups | Entry placement, mounting API, permitted audience and visible content |
| Consider a time interval | Keep room for one clearly labeled range control above the cards | Whether supported, choices, defaults, timezone and relation between charts |
| Expand a card | Read the same card in a wider view; keep a clear return path | Supported chart interactions and any readable chart equivalent |
| Return to the grid | Restore the originating card's focus and scroll position | No cross-visit or cross-identity persistence is specified |
| A chart cannot be shown | Reserve the chart area for a concise neutral explanation rather than a numeric substitute | Evidence needed to distinguish unsupported, unavailable, restricted or empty content; safe wording |

The neutral explanation is only a presentation slot. It does not assert that
the plugin can detect a reason or disclose it. The first design's own visible
state is always a generic placeholder with inventory pending, never "loading"
or "live"; the wireframes' wording is illustrative. A missing value must not be
depicted as zero or healthy.

No refresh control, live badge, last-updated claim or retention-range preset is
drawn. The later stages must establish any such behavior before it appears in
a revised design. A selected time range would not itself promise that data
exists for that interval or that different charts can be compared.

## Narrow screens and accessibility

```text
+-----------------------------------+
| < Back       Resource trends      |
| Generic placeholders only         |
| [Time-range-control space]        |
| [Explanatory context space]       |
|                                   |
| Sessions [provisional]            |
| +-------------------------------+ |
| | Generic trend placeholder     | |
| | [empty chart frame]           | |
| | [explanation]        [Expand] | |
| +-------------------------------+ |
| [Next generic card, then groups]  |
+-----------------------------------+
```

Cards become a single column in the same reading order. The expanded view also
fits that column; navigation and explanations wrap rather than force horizontal
page scrolling. Long eventual labels must have room to wrap, including when
localized. Avoid a fixed-height card that clips explanations or translated text.

Use heading hierarchy and visible keyboard focus. Tab reaches explicit controls
in reading order; controls use their native keyboard activation behavior.
Do not require hover,
color recognition or pointer-only chart gestures to understand the view. Reserve
room for a readable equivalent if real charts are later supported. Light and
dark presentations should keep text and boundaries legible without assigning
semantic meaning to color in this preliminary design.

## Questions this screen passes to the next phase

These questions are inputs to phase 2, not answers or an inventory:

- What supported information would help someone interpret each requested
  subject area, and what evidence establishes its meaning and availability?
- Which proposed cards or controls should be removed because no suitable
  information or capability exists? Are additional subject areas justified?
- Can any useful time range and chart relationship be supported, and what
  limitations must the screen explain?
- What audience, authorization, aggregation, sensitivity and privacy questions
  must be resolved before even choosing visible labels or availability wording?
- What actual runtime/API prerequisite permits the future plugin view, and who
  owns it? Which capabilities remain missing rather than implicitly promised?

This phase selects no metric names, formulas, units, data sources, refresh
behavior, retention or privacy semantics. It accesses no production data.

## Delivery sequence

The same owning worker continues [#1204](https://github.com/yousan/hataori/issues/1204),
rechecking current issue/hunk ownership, dependencies and review gates at each
handoff. The order is first screen design, evidence-based metric/data inventory
derived from it, revised screen design from that inventory, then plugin
implementation. Each later child is created and started only after the preceding
child merges and meets its Done gates. Implementation additionally waits for
the actual relevant #338 runtime/API prerequisite to merge, recorded by concrete
issue/PR and merge SHA; this document does not satisfy that gate.

This child delivers only this document. Its Done gates are independent Codex
deliverable review, separate privacy/authority review, the governing Claude
review for a Codex-authored plugin PR, applicable green final-head checks,
own-only diff against current main, ordinary merge, green actual-merge-main
checks and issue closure. Documentation exemptions in
[the CI policy](ci-policy.md) do not count as executed runtime tests.
The sequence tracker remains open and phase 2 waits; this assignment does not
authorize deployment, release/tag, production/config access or paid fallback.
