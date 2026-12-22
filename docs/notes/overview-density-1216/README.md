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

![Before: long synthetic output makes tall rows](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/notes/overview-density-1216/before-ja.png)

After, using the source and generated assets in this change:

![After: fifteen complete rows with two-line previews](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/notes/overview-density-1216/after-ja.png)

Detailed columns retain their existing single-line table:

![Detailed columns](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/notes/overview-density-1216/detailed-ja.png)

Narrow layout keeps horizontal scrolling inside Overview:

![Narrow Overview](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/notes/overview-density-1216/narrow-ja.png)

The focused browser test checks both languages, complete-row geometry, a
two-line preview, the complete output in the DOM, tooltip and Chrome
accessibility tree, keyboard navigation to the thread's expandable full output,
all detailed columns, and narrow-screen containment and row navigation.
The test fails on the unchanged build for both languages before the fix.

A separate no-output case uses 24 long titles with empty last output. It checks
that the omitted Last output column leaves Title wider than State and elapsed,
and that Title retains most of the table width. The latter catches the 40%
regression that a title-versus-age comparison alone would miss.
It fails on `8aac2ae0` (Title 496.4 px) and passes with the conditional width
(Title 868.7 px; State and elapsed 180.2 / 199.4 px in English / Japanese).

![No output: Title keeps the available space](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/notes/overview-density-1216/without-output-ja.png)

To reproduce, build with the pinned Node version as described in
`web/AGENTS.md`, then run:

```sh
go test ./cmd/hataori -run '^TestDashboardOverviewDensity$' -count=1 -v
```

Set `HATAORI_CHANNEL_SCREENSHOTS` to a disposable output directory to capture
the synthetic screenshots. `HATAORI_OVERVIEW_PAGE` can point to an earlier
extracted page build for the negative control; the same test must fail there.
