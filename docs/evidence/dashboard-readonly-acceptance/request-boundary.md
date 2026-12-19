# Dashboard request-boundary acceptance

Issue: [#1635](https://github.com/yousan/hataori/issues/1635), the Host/Origin
slice of [#190](https://github.com/yousan/hataori/issues/190).

## Tested revision and reproduction

Recorded on 2026-12-06, on Linux amd64 with Go 1.27.4. The exact tested
source revision is `4d26edc643ebd77521a9f0dc0f50e51b0148db24`, based on
main `d27bc14e912b6235038aea1919c30ddace669d7d`. Besides this record, the PR
adds one IPv6 Host/Origin row to the existing forwarded-port test matrix,
using #1635's allowance for an essential missing regression. It changes
no runtime behavior or timeouts. These results describe that revision,
not an arbitrary future main or a deployed instance.

In a disposable clone of `https://github.com/yousan/hataori`, run:

```sh
git switch --detach 4d26edc643ebd77521a9f0dc0f50e51b0148db24
go version
GOMAXPROCS=4 go test -count=1 -v \
  -run '^(TestTheLoopbackListenersHostsAndOrigins|TestTheWebListenersHostAndOrigin|TestTheLoopbackListenerRefusesAProxy|TestTheWebListenerOverTLS|TestBehindAProxy)$' \
  ./internal/dashboard
GOMAXPROCS=4 go test -count=1 -v \
  -run '^(TestDashboardThroughAForwardedPort|TestDashboardActOnTheLoopbackListener)$' \
  ./cmd/hataori
```

Expected: all seven named tests execute and PASS; neither command reports
SKIP or FAIL, and both exit 0. `-count=1` prevents cached results. No tmux
test, browser, real agent, provider login or external service is selected.

## Isolation and what reaches the boundary

- The dashboard package's existing `start`, `client`, `requestTo`, `do`
  and `signIn` helpers in
  [server_test.go](../../../internal/dashboard/server_test.go) start
  `dashboard.Listen`/`Serve` on real ephemeral `127.0.0.1:0` sockets.
  The client dials those sockets independently of the requested Host.
  Host/Origin validation and session verification run in the real server
  handler; these requests do not use a response recorder.
- `/events` in that fixture is a small substitute response behind the
  server's real boundary, rather than a real event subscription. The
  fixture's unused control API is a stub. Its synthetic `owner` signs in
  through a real single-use link exchange, yielding a listener-bound
  bearer session. All Host/Origin read/proxy cases below carry that valid
  session: a 401 cannot count as successful rejection.
- TLS tests use freshly generated self-signed certificates and keys. Only
  the test client disables certificate verification; requests still cross
  a real TLS socket. The web listener also binds only loopback.
- `TestBehindAProxy` configures `Proxy: "127.0.0.1"` and
  `URL: "https://Dash.Example.com:443/"`. The client connects directly from
  that permitted loopback peer, as the proxy's backend connection would.
  No actual reverse proxy, public HTTPS endpoint or DNS lookup is involved.
- The command-package checks in
  [dashboard_listeners_test.go](../../../cmd/hataori/dashboard_listeners_test.go)
  and [dashboard_act_test.go](../../../cmd/hataori/dashboard_act_test.go)
  run a real daemon with disposable `t.TempDir()` instance roots, synthetic
  owner/scope (`owner`, `s`) and a subprocess fake agent. No chat driver
  is configured; the tests start threads through the control socket.
  `TestDashboardThroughAForwardedPort` exchanges a `hataori signin`
  link through a separate ephemeral TCP relay, asserts that its port
  differs from the daemon's, and reads the real thread API and event
  stream (`/api/events`) through that relay. The action fixture reserves
  ephemeral TCP ports with `heldPort`; its listener hook passes real
  accepted connections to the daemon's HTTP server. This proves
  listener/forwarding behavior without SSH
  infrastructure; it does not exercise SSH authentication or reconnect.
- Cleanup belongs to the fixtures and covers their own listeners,
  daemon, session hosts and agents. No production root, service or config
  is used. This record omits temporary paths, runtime port numbers,
  credentials and sign-in URLs. Example domains and numeric header ports
  below are synthetic test inputs, not public listeners.

## Loopback Host and Origin matrix

`L` means `TestTheLoopbackListenersHostsAndOrigins`. Every row's Actual
column records the assertions that executed in that passing test. Each
comma-separated input in a row was checked individually. Fixed ports in
this table occur only in Host/Origin headers; the transport uses its
ephemeral loopback socket.

| Case | Request/input | Expected | Actual | Result |
| --- | --- | --- | --- | --- |
| L1 | GET `/events`, no Origin; Host `localhost:9999`, `LocalHost:1`, `127.0.0.1:65535`, `[::1]:8080` | 200 each | 200 each (L) | PASS |
| L2 | Same read with Host `localhost`, `127.0.0.1`, `[::1]`, or the listener's actual address | 200 each | 200 each (L) | PASS |
| L3 | Host `evil.example.com`, `evil.example.com:9999`, `127.0.0.2:9999`, `localhost.:9999`, `dash.localhost:9999`, `0.0.0.0:9999`, `127.1:9999`, `localhost:x`, `localhost:0`, `localhost:65536`, `localhost:09999`, `[::2]:9999`; each on `/`, `/events`, `/signin?t=x` | 403 each | 403 each (L) | PASS |
| L4 | GET `/events`; Host `localhost:9999`, Origin `http://localhost:9999` or `http://LOCALHOST:9999` | 200 each | 200 each (L) | PASS |
| L5 | Host `127.0.0.1:80`, Origin `http://127.0.0.1`; Host `[::1]:9999`, Origin `http://[::1]:9999` | 200 each | 200 each (L) | PASS |
| L6 | Host `localhost:9999`; Origin `http://localhost:9998`, `http://127.0.0.1:9999`, `https://localhost:9999`, `http://localhost:9999/x`, `http://localhost`, `http://user@localhost:9999`, `null`, `http://evil.example.com` | 403 each | 403 each (L) | PASS |

Matching is canonical: Host case and the default HTTP port are normalized
(L4/L5). Another loopback name, port or scheme is a different origin.
The IPv6 rows prove acceptance/refusal of bracketed IPv6 **Host/Origin
forms over a live IPv4 socket**; they do not claim an IPv6 transport run.

`F` means `TestDashboardThroughAForwardedPort`; `FPORT` denotes the actual
ephemeral relay port, never a fixed configured port.

| Case | Request/input through relay | Expected | Actual | Result |
| --- | --- | --- | --- | --- |
| F1 | Open the sign-in link with its authority changed to `localhost:FPORT`; read `/api/threads`, then `/api/events` with the resulting session | Thread list 200 containing the fake reply; SSE 200 with `text/event-stream`, then a message with id or kind within 10 seconds (`caught_up` also qualifies) | All assertions satisfied (F) | PASS |
| F2 | GET `/api/threads`; Host `localhost:FPORT`, Origin `http://localhost:FPORT`; Host `127.0.0.1:FPORT` without Origin; Host `[::1]:FPORT`, Origin `http://[::1]:FPORT` | 200 each | 200 each (F) | PASS |
| F3 | Same GET with Host `evil.example.com:FPORT` or `dash.localhost:FPORT`, no Origin | 403 each | 403 each (F) | PASS |
| F4 | Same GET with Host `localhost:FPORT`; Origin `http://localhost:1`, `http://127.0.0.1:FPORT`, `http://evil.example.com`, `null` | 403 each | 403 each (F) | PASS |

F2 checks all three allowed Host forms with the actual changed relay
port. Its new IPv6 row uses the same valid session and IPv4 TCP relay;
no IPv6 transport connection is claimed. The broader IPv6 header matrix
is L. F proves a real changed-port relay, rather than inferring that
boundary from an in-process handler invocation.

## Web and proxy-header matrix

`W` means `TestTheWebListenersHostAndOrigin`. `WHOST` is the web listener's
derived configured authority `127.0.0.1:WPORT`; `WPORT` is ephemeral. W
starts only the web listener, so its requests and sign-in use that
listener. `T`, `P` and `R` mean `TestTheWebListenerOverTLS`,
`TestBehindAProxy` and `TestTheLoopbackListenerRefusesAProxy` respectively.

| Case | Request/input | Expected | Actual | Result |
| --- | --- | --- | --- | --- |
| W1 | TLS GET `/events`, Host `WHOST`, Origin `https://WHOST`, valid web session | 200 | 200 (W) | PASS |
| W2 | TLS GET `/events`, Host `WHOST`, no Origin, valid web session | 200 | 200 (T) | PASS |
| W3 | TLS Host `evil.example.com`, `evil.example.com:WPORT`, `localhost:WPORT`, `127.0.0.1`, `127.0.0.1:1`; each on `/`, `/events`, `/signin?t=x` | 403 each | 403 each (W) | PASS |
| W4 | TLS GET `/events`, Host `WHOST`; Origin `http://evil.example.com`, `http://WHOST`, `https://127.0.0.1:1`, `https://WHOST/x`, `null` | 403 each | 403 each (W) | PASS |
| W5 | Named proxy-mode web listener: normalized Host `dash.example.com`, Origin `https://dash.example.com`, valid session, GET `/events` | 200 | 200 (P) | PASS |
| W6 | Same proxy-mode web listener, its bound socket address used as Host | 403 | 403 (P) | PASS |
| R1 | Loopback requests to `/`, `/events`, `/api/session`, valid local session; add each of `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `X-Real-IP`, `Via` separately, value `192.0.2.1` | 403 for all 18 combinations | 403 for all 18 (R) | PASS |
| R2 | Proxy-mode web GET `/events`, configured Host `dash.example.com`, valid web session, `X-Forwarded-For: 192.0.2.1` and `Via: 1.1 proxy` | 200 | 200 (R) | PASS |

## Read requests versus action requests

Missing Origin is allowed on ordinary signed-in reads (L1/L2, F2, W2).
A present foreign Origin is refused even on those reads. It is therefore
incorrect to require Origin on every GET, or to infer permission to POST
from a successful Origin-free GET.

`A` means `TestDashboardActOnTheLoopbackListener`, which uses a real
daemon, real HTTP requests, a valid local session and the fake agent.

| Case | Request/input | Expected | Actual | Result |
| --- | --- | --- | --- | --- |
| A1 | GET `/api/act/may` with no Origin and valid session | 200, `"may":true` | 200 and matching JSON (A) | PASS |
| A2 | POST `/api/act/check` with the listener's Origin and valid session | 200, `"needs":"nothing"` | 200 and matching JSON (A) | PASS |
| A3 | Valid POST `/api/send`, `/api/answer`, `/api/stop` with the listener's Origin and valid session | 204; fake-agent input/answer/interruption observed | 204 and corresponding event assertions satisfied (A) | PASS |
| A4 | POST `/api/send`, `/api/answer`, `/api/stop`, `/api/act/check`, `/api/act/verify` with no Origin, same valid session | 403 each | 403 each (A) | PASS |

This action matrix proves the mandatory-Origin distinction on loopback
POST routes; it is not an exhaustive acceptance of every action,
WebSocket handshake, passkey ceremony or web freshness rule. The read
matrix alone is not presented as proof of those remaining boundaries.

## Sanitized run receipt

The commands above exited 0. Selected output from that execution follows;
RUN/PAUSE/CONT scheduling lines are omitted. There were no SKIP lines.
The per-case actuals above come from the existing status/body/event
assertions in these tests, not from fabricated HTTP transcripts.

```text
go version go1.27.4 linux/amd64
--- PASS: TestTheLoopbackListenersHostsAndOrigins (0.11s)
--- PASS: TestTheWebListenersHostAndOrigin (0.05s)
--- PASS: TestTheWebListenerOverTLS (0.01s)
--- PASS: TestBehindAProxy (0.01s)
--- PASS: TestTheLoopbackListenerRefusesAProxy (0.03s)
PASS
ok  github.com/yousan/hataori/internal/dashboard  0.222s
--- PASS: TestDashboardThroughAForwardedPort (0.51s)
--- PASS: TestDashboardActOnTheLoopbackListener (3.32s)
PASS
ok  github.com/yousan/hataori/cmd/hataori  3.335s
```

`gofmt -l .` and `GOMAXPROCS=4 go vet ./...` also exited 0 without output.
No assertions or timeouts were weakened, and no implementation defect was
encountered in these runs.

## Focused regression sensitivity

Review identified the missing IPv6 Host form through the actual changed
relay port. The sole new assertion is F2's IPv6 row in the existing test.
To prove it detects broken behavior, the following disposable Go overlay
rejects bracketed IPv6 Hosts on loopback, without modifying tracked files:

```sh
python3 - <<'PY'
import json
import os
from pathlib import Path
import subprocess
import tempfile

source = Path.cwd() / 'internal/dashboard/server.go'
needle = 'return loopbackName(host)'
replacement = 'return loopbackName(host) && !strings.HasPrefix(host, "[::1]:")'
original = source.read_text()
assert original.count(needle) == 1
with tempfile.TemporaryDirectory(prefix='hataori-1635-mutation-') as tmp:
    broken = Path(tmp) / 'server.go'
    broken.write_text(original.replace(needle, replacement))
    overlay = Path(tmp) / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {str(source): str(broken)}}))
    result = subprocess.run(
        ['go', 'test', '-overlay', str(overlay), '-count=1', '-v', '-run',
         '^TestDashboardThroughAForwardedPort$', './cmd/hataori'],
        env={**os.environ, 'GOMAXPROCS': '4'}, text=True,
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(result.stdout)
    print('Mutation test exit:', result.returncode)
    assert result.returncode == 1
    assert 'Host [::1]:' in result.stdout and 'want 200' in result.stdout
PY
```

Actual: the Go test failed on the added row, exit 1, as intended. Sanitized
failure excerpt (the actual ephemeral port is replaced with `FPORT`):

```text
dashboard_listeners_test.go:153: Host [::1]:FPORT, Origin "http://[::1]:FPORT": 403 unknown host
    , want 200
--- FAIL: TestDashboardThroughAForwardedPort (0.44s)
Mutation test exit: 1
```

Sensitivity result: **PASS** (the deliberately broken behavior was
detected). Ordinary unmodified behavior passed F2 in the run above.

## Exact acceptance boundary and remaining work

This record proves the sentence **“A request with an unknown `Host` or a
foreign `Origin` is refused”** in the first checkbox of
[Appendix E, Dashboard, read-only](../../design/overview.md#dashboard-read-only),
for the tested loopback and web listeners. It supplies the listener-boundary
Host/Origin and changed-port API/event-stream evidence for the first
checkbox under **Dashboard: ways in, and typing into host tmux panes**.
It also records the read/POST distinction required by
[section 7.2](../../design/overview.md#72-dashboard).

It does **not** complete either entire checkbox: unauthenticated-route
coverage, unsafe non-loopback startup refusal, browser rendering and
cross-listener link/session isolation are separate assertions, not new
claims of this receipt. Nor does it establish actual SSH/reverse-proxy
infrastructure, IPv6 transport, TLS trust provisioning, browser credential
isolation, real-device passkeys, native desktop access, terminal/tmux
operation, macOS behavior, real-agent/chat acceptance, reconnect/restart
acceptance, deployment or rollout. Those platform/product checks remain
outside this PR. This record does not close #190 or alter its checkboxes.

The PR still needs its exact-head CI and required reviews (Codex and,
because this record is Codex-authored, Claude). The landing owner retains
the repository's merge-result and actual-main gates; the targeted receipt
here is not a full-suite or permission-to-merge receipt.
