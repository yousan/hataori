# Narrow Overview navigation diagnosis (#1495)

The original [macOS failure](https://github.com/yousan/hataori/actions/runs/47063425927/job/144105326010)
at `7db26ad7aa3419741475e3f873903dd31682b362` passed the density check
(15 complete rows, maximum height 36.1875, clamped output). It failed at
`narrow row still opens Work`. Its log has no DOM after that message, so it
does not establish which part of that conjunction failed.

The density fixture already waits for `.shell.narrow` on current main.
Commit `47af50131cd360083a3c3fe9f3a4c1d1800db4d3` added that synchronization
in PR #1399. Both PR #1399 and the other previously overlapping PR #1247
are merged; this change does not edit their files or shared navigation code.

The isolated `TestDashboardNarrowOverviewToWork` now preserves the earlier
wide keyboard-open, expand-output and return-to-Overview steps before
Detailed columns and the resize. Thread 1 is already selected when reopened.
It holds only the application's `(max-width: 720px)` change notification;
the browser's CSS viewport still changes normally. No timeout is extended.

- After releasing the notification and waiting for the application's narrow
  layout, both languages and both explicit appearances reach the exact
  selected thread, visible Work panel and visible full-output summary.
- `TestDashboardNarrowOverviewToWorkBeforeLayout` instead opens the row while
  CSS is narrow but React is wide, then releases the notification. The named
  final assertion fails: Work is active and row 1 is selected, but history has
  no thread and the narrow thread/summary are absent. The test captures that
  expected failure using the existing bounded diagnostic recorder.
- The existing blocked-click control still fails the same final assertion.

This is a deterministic fixture-ordering reproduction and coverage for the
existing synchronization, not proof of the original macOS event ordering
or a newly discovered product defect. The source distinguishes CSS readiness
from application readiness: the former does not prove the row's callback
will take the narrow navigation branch.

Linux focused results: all four synchronized cases and both negative controls
passed (46.237s); the negative controls require the final assertion to fail.
The original hosted failure is retained. No macOS browser execution was
performed for this change. #1533's validation-incomplete status and #1495's
original macOS diagnosis/repair acceptance remain open. Landing must obtain
the applicable genuine macOS/browser, merge-result, independent review and
exact actual-main evidence before treating the parent as complete. Shared
Work/navigation handoffs for PR #1427/#1428 are unchanged.
