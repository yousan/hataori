# Overview row density (#1216)

These screenshots use 24 synthetic threads served by
`TestDashboardOverviewDensity`, with repeated long output and one long title.
They contain no real accounts, conversations or provider output. The desktop
viewport is 1280×800; the narrow viewport is 390×844. The default view is
Current work, with technical columns disabled.

| Measurement | Before (English / Japanese) | After (English / Japanese) |
| --- | --- | --- |
| Fully visible rows, without scrolling | 1 / 1 | 15 / 15 |
| Maximum row height | 426.9 / 477.3 px | 36.2 / 36.2 px |
| Title width | 867.0 / 868.7 px | 410.4 / 418.7 px |
| Last output width | 137.4 / 137.4 px | 594.0 / 608.5 px |

The intentionally long fixture is more demanding than a short status message;
these measurements are not a claim about production row counts.

Before, using the unchanged build from `2879b4b0`:

![Before: long synthetic output makes tall rows](before-ja.png)

After, using the source and generated assets in this change:

![After: fifteen complete rows with two-line previews](after-ja.png)

Detailed columns retain their existing single-line table:

![Detailed columns](detailed-ja.png)

Narrow layout keeps horizontal scrolling inside Overview:

![Narrow Overview](narrow-ja.png)

The focused browser test checks both languages, complete-row geometry, a
two-line preview, the complete output in the DOM, tooltip and Chrome
accessibility tree, keyboard navigation to the thread's expandable full output,
all detailed columns, and narrow-screen containment and row navigation.
The test fails on the unchanged build for both languages before the fix.

To reproduce, build with the pinned Node version as described in
`web/AGENTS.md`, then run:

```sh
go test ./cmd/hataori -run '^TestDashboardOverviewDensity$' -count=1 -v
```

Set `HATAORI_CHANNEL_SCREENSHOTS` to a disposable output directory to capture
the synthetic screenshots. `HATAORI_OVERVIEW_PAGE` can point to an earlier
extracted page build for the negative control; the same test must fail there.
