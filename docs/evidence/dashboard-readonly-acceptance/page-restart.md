# Dashboard acceptance: an open page catching up after a daemon restart

Issue: [#1639](https://github.com/yousan/hataori/issues/1639), the
open-browser restart clause of the running-instance acceptance of
[#190](https://github.com/yousan/hataori/issues/190).

## What this record proves, and what it does not

It proves this clause of
[Appendix E, Dashboard, read-only](../../design/overview.md#dashboard-read-only):

> After a daemon restart the open page catches up with no gap and no
> repeat (the end-to-end test with a fake agent).

It proves it at the page level: one headless Chrome page stays open while
a disposable daemon with the fake agent stops and starts again, and the
conversation the page renders is compared with the thread's event log.
The stream-level half of the same clause was already proved without a
browser by the existing tests named below; this record keeps those tests
as they are and adds only the page-level boundary they did not cover.

It does not prove, and leaves to other checks:

- a real agent (Claude Code, Codex) or a real chat surface; this run uses
  the fake agent on pipes and no chat driver;
- a restart by a service manager, a restart of an installed or deployed
  instance, or a real device or browser other than headless Chrome;
- the `hataori connect` clause (SSH cut and reconnect) and the web
  listener, TLS or passkey paths;
- the terminal view of a thread (the page's terminal stream); the thread
  here has no terminal, so its tab is the conversation;
- an outage during which more events are written than one page of
  history.

It does not close #190 and claims no rollout or real-device acceptance.

## Tested revision and reproduction

Recorded on 2026-12-07 on macOS arm64 with Go 1.27.4 and headless Google
Chrome 158. The exact tested source revision is
`37791b62673f2aaa70bfddb6d8a1298ef64205ec`, based on main
`61152b9849ba428579ddceb9acd86283d075bc98`. Besides this record, that
revision adds one test file,
[dashboard_page_restart_test.go](../../../cmd/hataori/dashboard_page_restart_test.go),
using #1639's allowance for an essential missing regression. It changes
no runtime, page, protocol or existing test code, and no timeout.

In a disposable clone of `https://github.com/yousan/hataori`, with Chrome
or Chromium installed (or `HATAORI_TEST_CHROME` set to one), run:

```sh
git switch --detach 37791b62673f2aaa70bfddb6d8a1298ef64205ec
go version
GOMAXPROCS=4 go test -count=1 -v \
  -run '^(TestDashboardPageCatchesUpAfterDaemonRestart|TestDashboardFollowsTurnsAcrossReconnectAndRestart|TestDashboardEventStreamResumesAcrossARestart|TestDashboardConversation)$' \
  ./cmd/hataori
```

Expected: all four named tests execute and PASS, with no SKIP or FAIL,
and the command exits 0. Without a browser the two browser tests are
skipped outside CI; a skipped run is not a PASS of this record. In CI
they fail instead of skipping. CI runs the same tests on Linux and macOS
for every pushed head.

## Isolation

- Each test makes its own instance root under `t.TempDir()` with the
  fake agent as a subprocess on pipes, a synthetic scope `s`, a synthetic
  thread key and owner, and a bare repository made for the test. No chat
  driver is configured: threads are started and given input through the
  instance's control socket.
- The daemon runs inside the test process (`runDaemon`). Stopping it
  cancels it and waits for it to end; starting it again reads the same
  disposable root, as a restart of an installed daemon would.
- The dashboard listens on a loopback port reserved by the test
  (`heldPort`). The test keeps the port for the restarted daemon to listen
  on again at the same address; while no daemon listens, a connection to
  it is closed at once. The page's origin is therefore the same before
  and after the restart, as it is for a person's open tab.
- The browser is headless Chrome with a throwaway profile, driven over
  the DevTools protocol; it opens a single-use sign-in link from the
  instance. No cookie or credential of another profile is used.
- No production root, service, config, chat post, provider login,
  deployment, paid resource or public listener is involved. This record
  omits temporary paths, port numbers, credentials and sign-in links.

## Cases

`P` means the new `TestDashboardPageCatchesUpAfterDaemonRestart`. An
entry is written `kind:pos`: the page's rendered conversation entries,
read from the DOM (`.conv-list li[data-kind]`, their `data-kind` and
`data-pos`), and the authoritative list made from the thread's event log
read through the control socket with the same filter the existing
conversation test uses (`conversationOf`). Positions missing from both
lists (8, 9, 14, 15) are events of kinds the conversation does not list.
The live mark is the status bar's `.live` element: `on` or `off`, `@` the
last position the page's stream delivered.

| Case | Step | Expected | Actual (P) | Result |
| --- | --- | --- | --- | --- |
| P1 | Start a thread with input `reply marker-before-outage`; open the page, sign in, open the thread's tab | Live mark on; the page shows the log's conversation exactly | `on@8`; shown = log = `turn_started:4 input:5 text:6 turn_ended:7`; texts `marker-before-outage` | PASS |
| P2 | Mark the document (`window.__samePage`); stop the daemon | Live mark goes off by itself; the page keeps what it showed | `off@8`; shown unchanged | PASS |
| P3 | Hold the page off the network; start the daemon again on the same address; send `reply marker-during-catch-up` and wait for its turn to end | The turn is in the log; the page has not caught up yet: live mark still off, shown unchanged | `off@8`; shown `turn_started:4 … turn_ended:7`; log adds `turn_started:10 input:11 text:12 turn_ended:13` | PASS |
| P4 | Release the network hold; touch nothing else | The page reconnects by itself (live mark on) and shows the log's conversation exactly | `on@14`; shown = log = `turn_started:4 input:5 text:6 turn_ended:7 turn_started:10 input:11 text:12 turn_ended:13` | PASS |
| P5 | Send `reply marker-after-reconnect` | The new turn is shown live; the page shows the log's conversation exactly | `on@20`; shown = log = the eight entries above and `turn_started:16 input:17 text:18 turn_ended:19` | PASS |
| P6 | Compare the final rendering | Positions strictly increase (no repeat, no reorder); agent texts are `marker-before-outage`, `marker-during-catch-up`, `marker-after-reconnect`, each once, in order | Positions strictly increase; texts exactly those three, in that order | PASS |
| P7 | Read `window.__samePage` | Still set: the page was never reloaded or navigated | `true` | PASS |

The network hold in P3 is applied only after P2 saw the stream go off
because the daemon stopped. It exists to place the second message
deterministically between the restart and the page's catch-up, whenever
the browser's stream would retry; it replaces no server response. When
it is released the page reconnects to the restarted daemon through its
own retry, with no reload, navigation or script call by the test.

## Existing checks reused

| Test | What it proves | Result |
| --- | --- | --- |
| `TestDashboardEventStreamResumesAcrossARestart` (`cmd/hataori/dashboard_test.go`) | The event stream resumed from the last position after a restart gives every later event once; a live event reaches the stream within 2 seconds | PASS |
| `TestDashboardFollowsTurnsAcrossReconnectAndRestart` (`cmd/hataori/e2e_dashboard_test.go`) | A stream client without a browser follows turns across a cut mid-turn and a restart, without a gap or a repeat, compared with a fresh full read | PASS |
| `TestDashboardConversation` (`cmd/hataori/dashboard_conversation_test.go`) | The page's conversation after a network cut (no restart) has every event once, without a reload | PASS |

`web/src/threadEvents.ts` and the page's `Conversation` keep each event
once by position; P exercises the committed build of the page that
includes them. No existing test, assertion or timeout was changed.

## Sanitized run receipt

The command above exited 0 on the tested revision. RUN/PAUSE/CONT lines
are omitted. There were no SKIP lines.

```text
go version go1.27.4 darwin/arm64
--- PASS: TestDashboardEventStreamResumesAcrossARestart (0.46s)
    dashboard_page_restart_test.go:83: before the outage: live on@8, shown ["turn_started:4" "input:5" "text:6" "turn_ended:7"], texts ["marker-before-outage"]
    dashboard_page_restart_test.go:96: daemon stopped: live off@8, shown ["turn_started:4" "input:5" "text:6" "turn_ended:7"]
    dashboard_page_restart_test.go:114: daemon restarted, turn written, page not caught up: live off@8, shown ["turn_started:4" "input:5" "text:6" "turn_ended:7"], server ["turn_started:4" "input:5" "text:6" "turn_ended:7" "turn_started:10" "input:11" "text:12" "turn_ended:13"]
    dashboard_page_restart_test.go:121: caught up: live on@14, shown ["turn_started:4" "input:5" "text:6" "turn_ended:7" "turn_started:10" "input:11" "text:12" "turn_ended:13"], texts ["marker-before-outage" "marker-during-catch-up"]
    dashboard_page_restart_test.go:130: after the reconnect: live on@20, shown ["turn_started:4" "input:5" "text:6" "turn_ended:7" "turn_started:10" "input:11" "text:12" "turn_ended:13" "turn_started:16" "input:17" "text:18" "turn_ended:19"], texts ["marker-before-outage" "marker-during-catch-up" "marker-after-reconnect"]
--- PASS: TestDashboardPageCatchesUpAfterDaemonRestart (2.21s)
--- PASS: TestDashboardFollowsTurnsAcrossReconnectAndRestart (3.74s)
--- PASS: TestDashboardConversation (3.77s)
PASS
ok  github.com/yousan/hataori/cmd/hataori  4.738s
```

`gofmt -l .` printed nothing and `go vet ./...` exited 0. P also passed
eight runs in a row with `-count=8`.

## Focused regression sensitivity

Each mutation below was applied to the tested revision in a disposable
clone, P was run alone, and the tracked files were restored with
`git checkout -- internal/dashboard`. The page's committed build is
embedded in the binary, so mutating it changes what the test's browser
runs.

```sh
# M-server: a stream resumed from a position skips the next six.
perl -0pi -e 's/return strconv\.ParseUint\(v, 10, 64\)\n\}/n, err := strconv.ParseUint(v, 10, 64)\n\tif n > 0 { n += 6 }\n\treturn n, err\n}/' internal/dashboard/api.go
# M-page: the conversation does not read its history again when the stream opens again.
perl -0pi -e 's/opens:e\.opens\+1\}/opens:e.opens}/' internal/dashboard/page/assets/index-CvMcGlEA.js
# M-reload: the page reloads itself when its stream opens again.
perl -0pi -e 's/i\.onopen=\(\)=>\{/i.onopen=()=>{if(window.__opened)location.reload();window.__opened=1;/' internal/dashboard/page/assets/index-CvMcGlEA.js
```

| Mutation | P | Where it failed |
| --- | --- | --- |
| M-server and M-page together (the page cannot catch up) | FAIL | P4: shown `turn_started:4 input:5 text:6 turn_ended:7`, the log also has `turn_started:10 input:11 text:12 turn_ended:13` |
| M-server alone | FAIL | P5: the page caught up through its history read, then missed the live turn `turn_started:16 … turn_ended:19` |
| M-reload alone | FAIL | P4: after the reload the page shows no conversation where the open tab was |
| M-page alone | PASS | The stream resumed from the page's last position delivers the missing turn, so the page needs no history read here |

The last row is reported, not waived: the page has two ways to catch up
(the resumed stream and the history read), and either alone suffices for
this case. The test fails when both are broken, and when the reconnect
reloads the page. No implementation defect was found.
