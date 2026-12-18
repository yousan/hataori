# Dashboard sign-in and unauthenticated routes: live-daemon record

Acceptance evidence for #1633, part of #190 ("Last: running-instance
acceptance"). It records what a real, serving `hataori run` answered over
HTTP; it changes no code.

- **Tested revision:** `d27bc14e912b6235038aea1919c30ddace669d7d` (main), the
  `hataori` binary built from it with `go build ./cmd/hataori`.
- **Run:** 2026-12-06, Linux, Go from `go.mod`, Python 3 standard library for
  the probe.
- **Result:** 71 of 71 cases PASS on the loopback listener and 71 of 71 on the
  web listener. No case FAILED, none was skipped or mocked. No implementation
  defect was found.

## What this proves, and what it does not

It proves, for this revision, the first sentence of the first item of
[Appendix E, "Dashboard, read-only"](../../design/overview.md#dashboard-read-only)
for every HTTP route the dashboard has, with the exception stated below:

> Without a signed-in session every route but the sign-in routes and the
> page's own files, including the event stream and the terminal streams,
> answers 401.

and the server's half of the second item of
[Appendix E, "Dashboard: ways in"](../../design/overview.md#dashboard-ways-in-and-typing-into-host-tmux-panes):
the link exchange and an authorized read set no cookie, the session is
handed over in a JSON body (no redirect, nothing in an address), and a
session sent as a cookie or in the address is refused. With
[section 7.2](../../design/overview.md#72-dashboard) it also records the
single-use link: one exchange works, the reuse is refused.

Two WebSockets, `/api/operate` and `/api/attach`, are not 401 routes by
design: a browser sends no header with a WebSocket, so section 7.2 ("No
session cookie", and the attach route's description) has them take the
session as their first message and refuse there. The record checks exactly
that: the handshake (with the listener's Origin) is accepted, and an empty
session as the first message is answered `{"refused":"not signed in"}`
before anything else. So, read literally, the Appendix E sentence is **not**
met by these two routes: it does not name them among its exceptions, while
section 7.2 designs them this way. This record leaves that wording
difference open for #190 and does not count it as proved; it is not an
implementation defect, since the routes behave as section 7.2 says.

It does **not** prove, and #190 keeps open:

- the rest of the first Appendix E item (unknown `Host`, foreign `Origin`, a
  non-loopback listener without TLS or proxy): covered by existing tests
  (below), not re-recorded here;
- anything in a browser: cookie isolation between ports, the page's own
  requests, passkey registration and sign-in with an authenticator;
- a real agent, a real chat service, `hataori connect` over SSH, a real
  device or a real deployment, and rollout;
- the OS-private native listener and the first-run setup listener
  (`/api/setup`), which have no browser sign-in (see "Inventory").

This record does not close #190.

## Setup: a disposable instance

Everything ran under a fresh temporary directory (`$T` below) that was
removed afterwards. Nothing used a production instance, a real chat
service, a provider login, a public listener or a paid resource.

- **Root:** `$T/root`, a new instance root with the config below.
- **Identity and scope:** the synthetic person `owner` and one scope `s`
  whose client `chat` has no driver: no chat service is connected and
  nothing is posted.
- **Agent:** the `codex` adapter with `/bin/false` as its command. No thread
  is opened and no turn runs, so no agent is ever started; the release
  binary has no fake agent adapter (it is registered only in the test
  binary), and none is needed for sign-in.
- **Host terminals:** `host_terminals` and `host_input` are on, so that the
  operate route reaches its session check instead of refusing with "host
  input is off". tmux ran with `TMUX_TMPDIR=$T/tmux`, an empty socket
  directory, so the daemon could not see any other tmux server.
- **Listeners:** the loopback listener on `127.0.0.1:0` (the system picks the
  port) and the web listener on `127.0.0.1:<free port>`, served with TLS from a
  self-signed certificate for `localhost` made for this run and valid for one
  day. Its address is `https://localhost:<port>`.

Ports, the temporary directory and every token are replaced by placeholders
below. The probe never prints a token: the link's token and the session are
shown as `<link>` and `<session>`. After the run, neither link's token
appeared in the daemon's log.

### Commands

```sh
T=$(mktemp -d) && chmod 700 "$T"
go build -o "$T/hataori" ./cmd/hataori
mkdir -p "$T/root/config" "$T/home" "$T/tmux" && chmod 700 "$T/root" "$T/root/config" "$T/tmux"
cd "$T/root/config"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
  -subj /CN=localhost -addext subjectAltName=DNS:localhost -keyout key.pem -out cert.pem
chmod 600 key.pem cert.pem
PORT=$(python3 -I -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
cat > hataori.json <<EOF
{"owner":"owner","trigger":"!go","idle":"1h",
 "scopes":[{"key":"s","client":"chat","enabled":true}],
 "adapters":{"codex":{"command":"/bin/false"}},
 "host_terminals":true,"host_input":true,
 "dashboard":{"listen":"127.0.0.1:0",
   "web":{"listen":"127.0.0.1:$PORT","url":"https://localhost:$PORT","tls_cert":"cert.pem","tls_key":"key.pem"}}}
EOF
chmod 600 hataori.json
cd "$T"
HOME="$T/home" TMUX_TMPDIR="$T/tmux" TMUX= "$T/hataori" run --root "$T/root" 2> daemon.log &
DAEMON=$!
sleep 3
link() { "$T/hataori" signin --root "$T/root" "$@" | python3 -I -c 'import json,sys;print(json.load(sys.stdin)["link"])'; }
# save the probe below as $T/probe.py
python3 -I probe.py "$(link)" > loopback.md
python3 -I probe.py "$(link --web)" "$T/root/config/cert.pem" > web.md
kill "$DAEMON"; wait "$DAEMON"
rm -rf "$T"
```

Each link is fresh and used once, by its own probe run.

### The probe

Python 3 standard library only. Every answer is read for at most 4096 bytes
with a 5-second timeout on each read, and the WebSocket reads are exact reads
that fail on a closed connection. A stream route that answered with data
could not hold the probe, and a transport failure, a timeout or an answer
that is not the expected JSON is recorded as a FAIL row, not lost. Every
stream route answered 401 instead. A request that changes something
carries the listener's own `Origin`, as the page's would, so that it is refused by the session check and not earlier by the Origin
check.

```python
"""Probe one listener of a disposable hataori dashboard.

Usage: python3 -I probe.py <link> [<ca.pem>]
  link:   a fresh sign-in link from `hataori signin` (add --web for the web listener)
  ca.pem: the disposable certificate the web listener serves, to verify it

Prints a Markdown table. No token is printed: the link's token and the
session are replaced by <link> and <session>.
"""
import base64
import http.client
import json
import os
import re
import socket
import ssl
import sys
import urllib.parse

link = sys.argv[1]
u = urllib.parse.urlsplit(link)
HOST, PORT, TLS = u.hostname, u.port, u.scheme == "https"
CTX = ssl.create_default_context(cafile=sys.argv[2]) if TLS else None
ORIGIN = f"{u.scheme}://{HOST}:{PORT}"
LINK = u.fragment.removeprefix("t=")
SESSION = None
LIMIT = 4096  # bytes read from any answer, with a 5 s timeout: a stream cannot hold the probe


def redact(s):
    for secret, name in ((LINK, "<link>"), (SESSION, "<session>")):
        if secret:
            s = s.replace(secret, name)
    return s


def req(method, path, headers=None, body=None):
    """One request; a transport failure or timeout is answered as status "error", so its row is a FAIL."""
    try:
        return send(method, path, headers, body)
    except (OSError, http.client.HTTPException) as e:
        return "error", {}, f"{type(e).__name__}: {e}"


def obj(data):
    """data as a JSON object, or {} when it is not one."""
    try:
        v = json.loads(data)
    except ValueError:
        return {}
    return v if isinstance(v, dict) else {}


def send(method, path, headers, body):
    if TLS:
        c = http.client.HTTPSConnection(HOST, PORT, timeout=5, context=CTX)
    else:
        c = http.client.HTTPConnection(HOST, PORT, timeout=5)
    h = {"Host": f"{HOST}:{PORT}"}
    h.update(headers or {})
    if body is not None:
        h["Content-Type"] = "application/json"
    c.request(method, path, body=body, headers=h)
    r = c.getresponse()
    data = b"" if method == "HEAD" else r.read(LIMIT)
    out = (r.status, {k.lower(): v for k, v in r.getheaders()}, data.decode("utf-8", "replace").strip())
    c.close()
    return out


rows = []


def row(case, method, path, want, status, note, ok=None):
    if ok is None:
        ok = status in want if isinstance(want, tuple) else status == want
    want = "/".join(map(str, want)) if isinstance(want, tuple) else str(want)
    rows.append((case, method, redact(path), want, str(status), redact(note)[:90], "PASS" if ok else "FAIL"))


def first_line(s):
    return s.splitlines()[0] if s else ""


def exact(s, n):
    """Reads exactly n bytes, or raises: an EOF never loops, and the socket's timeout bounds each read."""
    data = b""
    while len(data) < n:
        b = s.recv(n - len(data))
        if not b:
            raise EOFError(f"connection closed after {len(data)} of {n} bytes")
        data += b
    return data


def ws(path, first):
    """A WebSocket handshake with the listener's Origin, then one text frame; returns the status and the first reply."""
    s = socket.create_connection((HOST, PORT), timeout=5)
    if TLS:
        s = CTX.wrap_socket(s, server_hostname=HOST)
    key = base64.b64encode(os.urandom(16)).decode()
    s.sendall((f"GET {path} HTTP/1.1\r\nHost: {HOST}:{PORT}\r\nOrigin: {ORIGIN}\r\nUpgrade: websocket\r\n"
               f"Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n").encode())
    head = b""
    while b"\r\n\r\n" not in head:
        if len(head) > LIMIT:
            raise ValueError("handshake answer too long")
        head += exact(s, 1)
    status, reply = int(head.split(b" ", 2)[1]), ""
    if status == 101:
        payload, mask = json.dumps(first).encode(), os.urandom(4)
        s.sendall(bytes([0x81, 0x80 | len(payload)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(payload)))
        hdr = exact(s, 2)
        if hdr[0] != 0x81:
            raise ValueError(f"first frame is not one unfragmented text frame: {hdr[0]:#x}")
        n = hdr[1] & 0x7F
        if n == 126:
            n = int.from_bytes(exact(s, 2), "big")
        if n > LIMIT:
            raise ValueError("first message too long")
        reply = exact(s, n).decode("utf-8", "replace").strip()
    s.close()
    return status, reply


# 1. Every session-guarded route, without a session. A request that changes
# something carries this listener's Origin, as the page's would, so that it
# reaches the session check.
GET_ROUTES = ["/api/threads", "/api/settings/conversation-limit", "/api/scopes", "/api/layout", "/api/thread",
              "/api/threadevents", "/api/events", "/api/terminal", "/api/hostscreen", "/api/limits",  # streams: events, terminal, hostscreen
              "/api/clients", "/api/trusts", "/api/workspace", "/api/hostterminals", "/api/me",
              "/api/act/may", "/api/operate/may", "/api/dashboard-access", "/api/passkeys",
              "/api/pluginviews", "/api/pluginview", "/api/native", "/api/no-such-route"]
POST_ROUTES = ["/api/settings/conversation-limit", "/api/act/check", "/api/act/verify", "/api/send", "/api/answer",
               "/api/stop", "/api/start/choose", "/api/operate/check", "/api/dashboard-access",
               "/api/passkeys/register/begin", "/api/passkeys/register/finish"]
for p in GET_ROUTES:
    for m in ("GET", "HEAD"):
        status, _, data = req(m, p)
        row("no session", m, p, 401, status, first_line(data))
for p in POST_ROUTES:
    status, _, data = req("POST", p, {"Origin": ORIGIN}, "{}")
    row("no session", "POST", p, 401, status, first_line(data))
status, _, data = req("DELETE", "/api/passkeys/x", {"Origin": ORIGIN})
row("no session", "DELETE", "/api/passkeys/x", 401, status, first_line(data))

# 2. The exceptions: the page's own files, the sign-in ceremony, and the two
# WebSockets, whose session is their first message.
status, _, page = req("GET", "/")
row("page file, no session", "GET", "/", 200, status, "the page's shell, no data", ok=status == 200 and '<div id="root">' in page)
status, _, data = req("GET", "/signin")
row("page file, no session", "GET", "/signin", 200, status, "the page's shell, no data", ok=status == 200 and '<div id="root">' in data)
asset = (re.findall(r'(?:src|href)="(/assets/[^"?#]+)"', page) or ["/assets/<none in the page>"])[0]
status, hdr, _ = req("GET", asset)
row("page file, no session", "GET", "/assets/<the page's script or style>", 200, status, f"{asset.rsplit('.', 1)[-1]}: {hdr.get('content-type')}")
status, _, data = req("GET", "/assets/no-such-file")
row("page file, no session", "GET", "/assets/no-such-file", 404, status, first_line(data))
if TLS:
    status, _, data = req("POST", "/api/passkeys/signin/begin", {"Origin": ORIGIN}, "{}")
    keys = sorted(obj(data)) if status == 200 else []
    row("passkey sign-in, no session", "POST", "/api/passkeys/signin/begin", 200, status, f"JSON keys: {keys}",
        ok=status == 200 and keys == ["ceremony", "options"])
    status, _, data = req("POST", "/api/passkeys/signin/finish", {"Origin": ORIGIN}, "{}")
    row("passkey sign-in, no session", "POST", "/api/passkeys/signin/finish", 401, status, first_line(data))
else:
    for p in ("/api/passkeys/signin/begin", "/api/passkeys/signin/finish"):
        status, _, data = req("POST", p, {"Origin": ORIGIN}, "{}")
        row("passkey sign-in, no session", "POST", p, 403, status, first_line(data))
for p, first in (("/api/operate", {"session": ""}), ("/api/attach", {"session": "", "thread": 1})):
    try:
        status, reply = ws(p, first)
        refused = obj(reply).get("refused")
    except (OSError, ValueError, EOFError) as e:  # a transport or protocol failure is a FAIL, not a lost table
        status, reply, refused = "error", f"{type(e).__name__}: {e}", None
    row("WebSocket, empty session as first message", "GET+Upgrade", p, "101 + not signed in", f"{status} + {refused}", reply,
        ok=status == 101 and refused == "not signed in")

# 3. The link: one exchange, one authorized read, the reuse refused.
status, hdr, data = req("GET", "/api/session", {"Authorization": "Link " + LINK})
SESSION = obj(data).get("session") if status == 200 else None
row("link exchange", "GET", "/api/session", 200, status,
    f"session in the JSON body: {bool(SESSION)}; Set-Cookie: {hdr.get('set-cookie', 'none')}; Location: {hdr.get('location', 'none')}",
    ok=status == 200 and bool(SESSION) and "set-cookie" not in hdr and "location" not in hdr)
status, hdr, data = req("GET", "/api/threads", {"Authorization": "Bearer " + (SESSION or "")})
try:
    body = json.loads(data)
except ValueError:
    body = None
READ = (bool(SESSION) and status == 200 and hdr.get("content-type", "").startswith("application/json")
        and body == [] and "set-cookie" not in hdr)  # a fresh instance has no thread
row("authorized read", "GET", "/api/threads", 200, status,
    f"Content-Type: {hdr.get('content-type')}; Set-Cookie: {hdr.get('set-cookie', 'none')}; body: {data[:40]}", ok=READ)
# The cases below mean something only once the session was shown to work: without it, each is a FAIL.
PRE = "" if READ else "; FAIL: the exchange or the authorized read failed first"
status, hdr, data = req("GET", "/api/session", {"Authorization": "Link " + LINK})
row("link reused", "GET", "/api/session", 401, status, first_line(data) + PRE,
    ok=READ and status == 401 and '"session"' not in data)

# 4. The session works only as a bearer header: not as a cookie, not in the address.
status, _, data = req("GET", "/api/threads", {"Cookie": "hataori-session=" + (SESSION or "")})
row("session as a cookie", "GET", "/api/threads", 401, status, first_line(data) + PRE, ok=READ and status == 401)
status, _, data = req("GET", "/api/threads?session=" + urllib.parse.quote(SESSION or "") + "&token=" + urllib.parse.quote(SESSION or ""))
row("session in the address", "GET", "/api/threads?session=<session>&token=<session>", 401, status, first_line(data) + PRE,
    ok=READ and status == 401)

print(f"Listener: {u.scheme}://<loopback>:<ephemeral port>")
print()
print("| Case | Method | Path | Expected | Actual | Answer | Result |")
print("|---|---|---|---|---|---|---|")
for r in rows:
    print("| " + " | ".join(c.replace("|", "\\|") for c in r) + " |")
print()
print("PASS:", sum(r[6] == "PASS" for r in rows), "FAIL:", sum(r[6] == "FAIL" for r in rows))
```

## Inventory

Every route `internal/dashboard` registers at this revision
(`grep -n 'HandleFunc("\|mux.Handle("' internal/dashboard/*.go`), and how
`handler` in `internal/dashboard/server.go` treats it before the route runs.
No other package adds a route: `Server.Handle` has no caller outside tests.

| Class | Routes | Without a session |
|---|---|---|
| Page's own files (`isPageFile`) | `GET /`, `GET /signin`, `GET /assets/…` | Served: the page holds no data; it reads its session from its own storage. The probe fetches the first asset the page names, and a missing one. |
| Sign-in (`signInRoute`) | `GET /api/session` (trade a link, `Authorization: Link <token>`), `POST /api/passkeys/signin/begin`, `POST /api/passkeys/signin/finish` | Answered without a session: that is what they are for. |
| WebSocket, session in the first message | `GET /api/operate`, `GET /api/attach` | Handshake accepted with the listener's Origin; refused in the first message. |
| Read and stream routes (`api.go`, `conversation_limit.go`, `terminal.go`, `plugin_views.go`, `member.go`, `native.go`, `passkeys.go`, `act.go`, `operate.go`) | `GET` `/api/threads`, `/api/settings/conversation-limit`, `/api/scopes`, `/api/layout`, `/api/thread`, `/api/limits`, `/api/clients`, `/api/trusts`, `/api/workspace`, `/api/hostterminals`, `/api/me`, `/api/act/may`, `/api/operate/may`, `/api/dashboard-access`, `/api/passkeys`, `/api/pluginviews`, `/api/pluginview`, `/api/native`, `/api/threadevents` (a thread's past events, finite); Server-Sent Events streams `/api/events`, `/api/terminal`, `/api/hostscreen` | 401 |
| Routes that change something (`changeRoute`, `conversation_limit.go`) | `POST` `/api/settings/conversation-limit`, `/api/act/check`, `/api/act/verify`, `/api/send`, `/api/answer`, `/api/stop`, `/api/start/choose`, `/api/operate/check`, `/api/dashboard-access`, `/api/passkeys/register/begin`, `/api/passkeys/register/finish`; `DELETE /api/passkeys/{id}` | 401 (after the Origin check) |
| No such route | for example `/api/no-such-route` | 401: the session check comes before the router. |

Outside this inventory, because neither has browser sign-in: the native
listener (`Config.Native`, an OS-private transport whose session is the
owner's by construction and which refuses any `Authorization` header), and
`SetupHandler`, the first-run listener that serves only the page, the
identity route and `/api/setup`.

## Results

Two runs of the same probe against one daemon: its loopback listener and its
web listener. "Expected → actual" is the HTTP status; for the WebSockets it
is the handshake status and the first message's `refused` reason.

| # | Case | Method | Path | Loopback: expected → actual | Web (TLS): expected → actual | Result |
|---|---|---|---|---|---|---|
| 1 | no session | GET | `/api/threads` | 401 → 401 | 401 → 401 | PASS |
| 2 | no session | HEAD | `/api/threads` | 401 → 401 | 401 → 401 | PASS |
| 3 | no session | GET | `/api/settings/conversation-limit` | 401 → 401 | 401 → 401 | PASS |
| 4 | no session | HEAD | `/api/settings/conversation-limit` | 401 → 401 | 401 → 401 | PASS |
| 5 | no session | GET | `/api/scopes` | 401 → 401 | 401 → 401 | PASS |
| 6 | no session | HEAD | `/api/scopes` | 401 → 401 | 401 → 401 | PASS |
| 7 | no session | GET | `/api/layout` | 401 → 401 | 401 → 401 | PASS |
| 8 | no session | HEAD | `/api/layout` | 401 → 401 | 401 → 401 | PASS |
| 9 | no session | GET | `/api/thread` | 401 → 401 | 401 → 401 | PASS |
| 10 | no session | HEAD | `/api/thread` | 401 → 401 | 401 → 401 | PASS |
| 11 | no session | GET | `/api/threadevents` | 401 → 401 | 401 → 401 | PASS |
| 12 | no session | HEAD | `/api/threadevents` | 401 → 401 | 401 → 401 | PASS |
| 13 | no session | GET | `/api/events` | 401 → 401 | 401 → 401 | PASS |
| 14 | no session | HEAD | `/api/events` | 401 → 401 | 401 → 401 | PASS |
| 15 | no session | GET | `/api/terminal` | 401 → 401 | 401 → 401 | PASS |
| 16 | no session | HEAD | `/api/terminal` | 401 → 401 | 401 → 401 | PASS |
| 17 | no session | GET | `/api/hostscreen` | 401 → 401 | 401 → 401 | PASS |
| 18 | no session | HEAD | `/api/hostscreen` | 401 → 401 | 401 → 401 | PASS |
| 19 | no session | GET | `/api/limits` | 401 → 401 | 401 → 401 | PASS |
| 20 | no session | HEAD | `/api/limits` | 401 → 401 | 401 → 401 | PASS |
| 21 | no session | GET | `/api/clients` | 401 → 401 | 401 → 401 | PASS |
| 22 | no session | HEAD | `/api/clients` | 401 → 401 | 401 → 401 | PASS |
| 23 | no session | GET | `/api/trusts` | 401 → 401 | 401 → 401 | PASS |
| 24 | no session | HEAD | `/api/trusts` | 401 → 401 | 401 → 401 | PASS |
| 25 | no session | GET | `/api/workspace` | 401 → 401 | 401 → 401 | PASS |
| 26 | no session | HEAD | `/api/workspace` | 401 → 401 | 401 → 401 | PASS |
| 27 | no session | GET | `/api/hostterminals` | 401 → 401 | 401 → 401 | PASS |
| 28 | no session | HEAD | `/api/hostterminals` | 401 → 401 | 401 → 401 | PASS |
| 29 | no session | GET | `/api/me` | 401 → 401 | 401 → 401 | PASS |
| 30 | no session | HEAD | `/api/me` | 401 → 401 | 401 → 401 | PASS |
| 31 | no session | GET | `/api/act/may` | 401 → 401 | 401 → 401 | PASS |
| 32 | no session | HEAD | `/api/act/may` | 401 → 401 | 401 → 401 | PASS |
| 33 | no session | GET | `/api/operate/may` | 401 → 401 | 401 → 401 | PASS |
| 34 | no session | HEAD | `/api/operate/may` | 401 → 401 | 401 → 401 | PASS |
| 35 | no session | GET | `/api/dashboard-access` | 401 → 401 | 401 → 401 | PASS |
| 36 | no session | HEAD | `/api/dashboard-access` | 401 → 401 | 401 → 401 | PASS |
| 37 | no session | GET | `/api/passkeys` | 401 → 401 | 401 → 401 | PASS |
| 38 | no session | HEAD | `/api/passkeys` | 401 → 401 | 401 → 401 | PASS |
| 39 | no session | GET | `/api/pluginviews` | 401 → 401 | 401 → 401 | PASS |
| 40 | no session | HEAD | `/api/pluginviews` | 401 → 401 | 401 → 401 | PASS |
| 41 | no session | GET | `/api/pluginview` | 401 → 401 | 401 → 401 | PASS |
| 42 | no session | HEAD | `/api/pluginview` | 401 → 401 | 401 → 401 | PASS |
| 43 | no session | GET | `/api/native` | 401 → 401 | 401 → 401 | PASS |
| 44 | no session | HEAD | `/api/native` | 401 → 401 | 401 → 401 | PASS |
| 45 | no session | GET | `/api/no-such-route` | 401 → 401 | 401 → 401 | PASS |
| 46 | no session | HEAD | `/api/no-such-route` | 401 → 401 | 401 → 401 | PASS |
| 47 | no session | POST | `/api/settings/conversation-limit` | 401 → 401 | 401 → 401 | PASS |
| 48 | no session | POST | `/api/act/check` | 401 → 401 | 401 → 401 | PASS |
| 49 | no session | POST | `/api/act/verify` | 401 → 401 | 401 → 401 | PASS |
| 50 | no session | POST | `/api/send` | 401 → 401 | 401 → 401 | PASS |
| 51 | no session | POST | `/api/answer` | 401 → 401 | 401 → 401 | PASS |
| 52 | no session | POST | `/api/stop` | 401 → 401 | 401 → 401 | PASS |
| 53 | no session | POST | `/api/start/choose` | 401 → 401 | 401 → 401 | PASS |
| 54 | no session | POST | `/api/operate/check` | 401 → 401 | 401 → 401 | PASS |
| 55 | no session | POST | `/api/dashboard-access` | 401 → 401 | 401 → 401 | PASS |
| 56 | no session | POST | `/api/passkeys/register/begin` | 401 → 401 | 401 → 401 | PASS |
| 57 | no session | POST | `/api/passkeys/register/finish` | 401 → 401 | 401 → 401 | PASS |
| 58 | no session | DELETE | `/api/passkeys/x` | 401 → 401 | 401 → 401 | PASS |
| 59 | page file, no session | GET | `/` | 200 → 200 | 200 → 200 | PASS |
| 60 | page file, no session | GET | `/signin` | 200 → 200 | 200 → 200 | PASS |
| 61 | page file, no session | GET | `/assets/<the page's script or style>` | 200 → 200 | 200 → 200 | PASS |
| 62 | page file, no session | GET | `/assets/no-such-file` | 404 → 404 | 404 → 404 | PASS |
| 63 | passkey sign-in, no session | POST | `/api/passkeys/signin/begin` | 403 → 403 | 200 → 200 | PASS |
| 64 | passkey sign-in, no session | POST | `/api/passkeys/signin/finish` | 403 → 403 | 401 → 401 | PASS |
| 65 | WebSocket, empty session as first message | GET+Upgrade | `/api/operate` | 101 + not signed in → 101 + not signed in | 101 + not signed in → 101 + not signed in | PASS |
| 66 | WebSocket, empty session as first message | GET+Upgrade | `/api/attach` | 101 + not signed in → 101 + not signed in | 101 + not signed in → 101 + not signed in | PASS |
| 67 | link exchange | GET | `/api/session` | 200 → 200 | 200 → 200 | PASS |
| 68 | authorized read | GET | `/api/threads` | 200 → 200 | 200 → 200 | PASS |
| 69 | link reused | GET | `/api/session` | 401 → 401 | 401 → 401 | PASS |
| 70 | session as a cookie | GET | `/api/threads` | 401 → 401 | 401 → 401 | PASS |
| 71 | session in the address | GET | `/api/threads?session=<session>&token=<session>` | 401 → 401 | 401 → 401 | PASS |

What some of the answers said, the same on both listeners unless noted:

- Every 401 of a guarded route: `not signed in` (a HEAD has no body).
- Passkey sign-in on the loopback listener (rows 63–64): 403 `passkeys are
  for the web listener: here, SSH or this machine is already the proof`. On
  the web listener, `begin` answered 200 with exactly the keys `ceremony` and
  `options` (a WebAuthn challenge, no data), and `finish` with no ceremony answered 401
  `this passkey sign-in has expired, was finished, or belongs to another
  sign-in: start again`.
- WebSockets (rows 65–66): first message `{"refused":"not signed in"}`.
- Link exchange (row 67): 200, the session in the JSON body, no `Set-Cookie`,
  no `Location`.
- Authorized read (row 68): 200 `application/json`, body `[]` (no thread
  exists), no `Set-Cookie`.
- Rows 69–71 count only after rows 67–68 passed: if the exchange or the
  authorized read failed, the probe marks them FAIL, so a 401 there cannot
  pass for want of a session.
- Link reused (row 69): 401 `this sign-in link was used or has expired: ask
  for a new one`, no session in the answer.

The link is a page address whose token is in the fragment
(`https://localhost:<port>/signin#t=<link>`): the probe sent the token only
in the `Authorization: Link` header of the exchange, and the session only in
`Authorization: Bearer`, except in rows 70–71, which send it as a cookie and
in the address on purpose, and are refused.

## Existing checks this reuses

The record repeats none of them; they cover what a single run cannot, and
they passed at the tested revision:

```sh
go test -count=1 ./internal/dashboard/ -run 'TestEveryDataRouteNeedsASession$|TestALinkWorksOnce$|TestOperateFirstMessage$'
go test -count=1 ./cmd/hataori/ -run 'TestSignInThroughTheDaemon$|TestDashboardLinksAndSessionsStayOnTheirListener$|TestDashboardThroughAForwardedPort$|TestDaemonRefusesAnOpenDashboard$|TestDashboardAttachShutdownNotificationControl$'
```


| Check | What it proves |
|---|---|
| `internal/dashboard/server_test.go:TestEveryDataRouteNeedsASession` | 401 without a session, with a made-up session, a cookie, another scheme, a bare token, or the session in the address, for GET and HEAD. |
| `internal/dashboard/server_test.go:TestALinkWorksOnce` | The token is in the fragment; a crawler's fetch uses nothing up; HEAD of the exchange uses nothing up; one exchange, no cookie, no redirect; the reuse is refused. |
| `cmd/hataori/dashboard_test.go:TestSignInThroughTheDaemon` | The same through `hataori signin` and a running daemon, for `/api/threads`. |
| `cmd/hataori/dashboard_listeners_test.go:TestDashboardLinksAndSessionsStayOnTheirListener` | A link or a session of one listener is refused on the other. |
| `cmd/hataori/dashboard_listeners_test.go:TestDashboardThroughAForwardedPort` | Host and Origin checks of the loopback listener through a forwarded port. |
| `cmd/hataori/dashboard_test.go:TestDaemonRefusesAnOpenDashboard` | A non-loopback listener without TLS or proxy does not start. |
| `internal/dashboard/operate_test.go:TestOperateFirstMessage` | The operate WebSocket refuses a missing or made-up session in its first message. |
| `cmd/hataori/dashboard_attach_shutdown_control_test.go:TestDashboardAttachShutdownNotificationControl` | Among its steps, through a serving dashboard, the attach WebSocket refuses an invalid session in its first message. |

The remaining boundary is the one this record adds: every route of the
inventory, including all three stream routes, the change routes and an
unregistered path, against a serving daemon on both listeners. The unit
tests check a sample of paths; the session check itself is one place in
`handler`, before the router, so a route added later is guarded unless it is
added to `isPageFile`, `signInRoute` or the two WebSocket exceptions. No new
test was needed: no case found a gap that a focused regression would close.
