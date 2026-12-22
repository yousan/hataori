# Read-only terminal and request-method acceptance

Issue: [#1640](https://github.com/yousan/hataori/issues/1640), the read-only
terminal slice of [#190](https://github.com/yousan/hataori/issues/190).

## Revision and reproduction

Executed on 2026-12-06 UTC, on Linux amd64, with Go 1.27.4 and Google Chrome
138.0.7204.49. The exact tested source revision is
`61152b9849ba428579ddceb9acd86283d075bc98`. The working tree was clean for
both runs. This PR adds only this receipt; it changes no source, tests,
timeouts or assets. The committed `internal/dashboard/page` tree was
`f2b6c92b976b10ba9bfe5820475a41a673e1a22a`; no browser build was performed.

From a disposable checkout at that revision, run these selectors serially:

```sh
git switch --detach 61152b9849ba428579ddceb9acd86283d075bc98
go version
google-chrome --version
GOMAXPROCS=4 go test ./internal/dashboard \
  -run '^TestOnlyReadsAreServed$' -count=1 -parallel=1 -timeout=2m -v
CI=1 HATAORI_TEST_CHROME="$(command -v google-chrome)" GOMAXPROCS=4 \
  go test ./cmd/hataori -run '^TestDashboardTerminalPaneIsReadOnly$' \
  -count=1 -parallel=1 -timeout=3m -v
```

The browser command used the resolved existing Chrome executable. Its
machine-specific absolute path is omitted. `CI=1` makes missing Chrome
fatal instead of allowing the helper's local skip. Expected: both named
tests execute and PASS, with exit 0 and no SKIP. `-count=1` disables cached
test results. No other tests, real-agent opt-ins or tmux tests were selected.

Actual stdout/stderr (complete test output; neither run needed a retry):

```text
=== RUN   TestOnlyReadsAreServed
--- PASS: TestOnlyReadsAreServed (0.11s)
PASS
ok  	github.com/yousan/hataori/internal/dashboard	0.135s

=== RUN   TestDashboardTerminalPaneIsReadOnly
=== PAUSE TestDashboardTerminalPaneIsReadOnly
=== CONT  TestDashboardTerminalPaneIsReadOnly
--- PASS: TestDashboardTerminalPaneIsReadOnly (2.96s)
PASS
ok  	github.com/yousan/hataori/cmd/hataori	2.986s
```

Both processes exited 0. PAUSE/CONT is Go's `t.Parallel` scheduling, not a
skip; this invocation selected just one test with parallelism limited to 1.

## Isolation and observation

- The command test's `terminalRoot`, `newPaneRig` and `newBrowser` helpers
  run the real daemon and committed dashboard page, with a subprocess fake
  agent and a disposable local Git repository. The test config and state
  live under `t.TempDir()`. No real chat adapter or agent provider is used.
- The dashboard binds `127.0.0.1:0`. Chrome uses headless mode, a fresh
  temporary profile, an ephemeral DevTools port and a loopback DevTools
  connection. Its existing helper disables background networking and
  extensions. No production config, public listener, physical device,
  provider login, paid resource or deployment is involved.
- The synthetic viewer is `grace`, with scope `s` and `control.OpRead`,
  distinct from synthetic `owner`. A fixture hook supplies that caller;
  this is not a real chat identity/permission-provisioning acceptance.
  Sign-in, HTTP requests, browser rendering and fake-agent terminal/session
  activity still cross the real fixture boundaries.
- DevTools Network observation starts before page navigation. The test
  waits for visible output/query markers, verifies textarea focus, then
  exercises input. A second control-socket turn emits more queries while
  focused. It waits for that turn to finish, waits one further second and
  drains browser events before inspecting them.
- The method test's `start`/`signIn`/`do` helpers use a real ephemeral
  loopback HTTP server and a valid signed-in session. Its control API is a
  stub and `/events` a fixture handler. Method refusal is the real server
  boundary, not a mocked response and not an agent-action test.
- Existing fixture cleanup owns its browser/process groups, daemon,
  sessions and temporary files. Runtime addresses, sign-in links, tokens,
  local paths and machine identities are not included in this receipt.

## Executed cases

Each Actual entry below describes assertions in the passing named test,
not an additional packet capture or a separate instrumented run.

| Case | Expected | Actual | Result |
| --- | --- | --- | --- |
| Browser typing | Focused terminal receives attempted `typed-keys` and `Input.insertText` with `inserted-text`; nothing is sent back | Focus assertion and subsequent request/turn/log assertions passed | PASS |
| Browser control keys | Enter, Ctrl+C, Escape, ArrowUp and Tab cause no input-bearing request or interrupted turn | DevTools key-down/key-up attempts completed; request and completion assertions passed | PASS |
| Paste | A DOM `ClipboardEvent` containing `pasted-text` causes no input-bearing request | Synthetic paste dispatched to the textarea; request/turn/log assertions passed | PASS |
| Terminal response queries | Primary/secondary device attributes, cursor position, status, window size and foreground/background colour queries cause no returned input | Query markers rendered before and after focus; request/turn assertions passed | PASS |
| Browser HTTP | At least one request is observed; each non-data/about request is same-origin GET/HEAD without a body, on an allowed route or asset path | All recorded requests satisfied those assertions; settings permission discovery was observed as plain GET without query | PASS |
| URL/header channels | Route parameters and headers conform to the test's allowlists; decoded addresses contain no tested input/query markers or control characters | Parameter, header and decoded-address assertions passed | PASS |
| WebSocket | No page WebSocket is created | No `Network.webSocketCreated` event observed | PASS |
| Agent turns | Exactly two turns, both initiated through the test control socket, complete normally | Turn count was 2; observed starts were by `caller`, observed ends were `completion` | PASS |
| Terminal/server logs and CSP | No tested text markers in terminal logs, no server input/upgrade-drop messages and no recorded CSP violation | Existing log substring and CSP assertions passed | PASS |

### Method-refusal matrix

`TestOnlyReadsAreServed` sent each method below to **each** of `/`, `/events`,
`/any`, `/no-such-route` and `/signin?t=x`, with a valid session: 40 requests.
The assertion is the response status, not an assertion about `Allow` headers.

| Method | Expected for all five targets | Actual | Result |
| --- | --- | --- | --- |
| POST | 405 Method Not Allowed | 405 for all five | PASS |
| PUT | 405 Method Not Allowed | 405 for all five | PASS |
| PATCH | 405 Method Not Allowed | 405 for all five | PASS |
| DELETE | 405 Method Not Allowed | 405 for all five | PASS |
| OPTIONS | 405 Method Not Allowed | 405 for all five | PASS |
| TRACE | 405 Method Not Allowed | 405 for all five | PASS |
| CONNECT | 405 Method Not Allowed | 405 for all five | PASS |
| PROPFIND | 405 Method Not Allowed | 405 for all five | PASS |

## Current action exceptions: source inventory, not executed action receipts

At the tested revision, `internal/dashboard/passkeys.go:changeRoute`,
`act.go:actPaths` and `server.go` distinguish method permission from action
authorization. Allowing a method past the generic read-only guard does not
grant a read-only caller the action. The current exceptions are:

| Family | Routes/methods | Boundary retained |
| --- | --- | --- |
| Passkeys | POST `/api/passkeys/signin/begin`, `/signin/finish`, `/register/begin`, `/register/finish` under `/api/passkeys`; DELETE `/api/passkeys/{id}` | Sign-in ceremony, registration proof and the person's own credentials remain separate checks |
| Operate | POST `/api/operate/check`; GET WebSocket `/api/operate` | Origin/session checks, owner/core permission, host-input configuration and web-listener verification apply |
| Thread actions | POST `/api/act/check`, `/api/act/verify`, `/api/send`, `/api/answer`, `/api/stop`, `/api/start/choose`; GET WebSocket `/api/attach` | Owner/core permission and applicable recent web verification apply; attach is the authorized terminal-input exception |
| Existing settings/access decisions | POST `/api/settings/channel-name`, `/api/settings/conversation-limit`, `/api/dashboard-access` | Existing route-specific permission/decision checks apply; inclusion here records current source, not new authority |

The passkey shorthand above expands, for example, `/signin/finish` to
`/api/passkeys/signin/finish`. The server requires a matching Origin for
changing requests and operate/attach handshakes. An authorized owner action
is not a failure of read-only viewing. This browser run grants only OpRead
and observes no action-bearing request or WebSocket; it does **not** execute
forged calls to every exception or prove every action's refusal policy.

## Acceptance scope and limits

This receipt supports the **fourth checkbox** of Appendix E's
[Dashboard, read-only](../../design/overview.md#dashboard-read-only): the
generic non-read method refusals in the matrix and the read-only terminal
page's lack of observed input transmission. It does not establish that
entire compound checkbox, authorize checking it off, or close #190.

- Passing test output identifies the executed assertions; it does not
  provide a HAR, raw DevTools transcript or syscall trace. Observation is
  bounded to this fixture and the test's collection window. URL/header
  checks have the exact allowlists implemented by that revision.
- Terminal log checks search for `typed-keys`, `inserted-text` and
  `pasted-text`. Logs may not echo every input byte; absence of those
  strings and absence of extra turns are **not universal OS byte-level
  proof**. The test does not trace every write to every terminal.
- Paste is a synthetic DOM clipboard event, not a physical clipboard
  permission/desktop integration test. Keys use DevTools, not hardware.
- No successful owner attachment, host-terminal/tmux operation, real-agent
  behavior, physical Mac/Windows behavior, native app, TLS/passkey device
  ceremony, provider login or production rollout is accepted by these runs.
  Those boundaries retain their separate evidence and authorization gates.
- The method matrix covers its listed targets; action-exception behavior
  above is explicitly source inspection, not a runtime PASS. The browser
  fixture substitutes the caller identity, not the request/terminal checks.
- No failures were observed in these two runs. A later failure must retain
  its result and cause; this receipt is not a retry policy or permission to
  rerun unchanged failures until green. Future source revisions require
  their own evidence; these results are pinned to the SHA above.

Independent Codex and Claude reviews, applicable hosted checks, authorized
merge validation and containing-main verification remain delivery gates.
This document changes no permission boundary and does not substitute for
those reviews or for any unexecuted platform/owner acceptance.
