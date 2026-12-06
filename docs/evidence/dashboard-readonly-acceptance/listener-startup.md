# Dashboard listener startup acceptance

Issue: [#1637](https://github.com/yousan/hataori/issues/1637), a bounded part
of [#190](https://github.com/yousan/hataori/issues/190).

This record covers only the network-startup sentence in Appendix E,
[Dashboard, read-only](../../design/overview.md#dashboard-read-only):

> With a listening address other than loopback and neither TLS nor a named
> reverse proxy, the dashboard does not start.

It also checks that the allowed loopback, local TLS and named-proxy fixture
configurations actually serve, and that incomplete or malformed counterparts
leave no dashboard serving. Request authorization, browser behavior, real
agents, real chat services, SSH, real devices, macOS runtime and rollout are
outside this record. This does not close #190 or its other Appendix E gates.

## Revision and isolation

Tested implementation: `d27bc14e912b6235038aea1919c30ddace669d7d`.
The acceptance PR changes only this record, not the implementation or tests.
Observed on Linux/amd64 at 2026-12-06T04:12:52Z with Go 1.27.4,
Python 3.12.3 and OpenSSL 3.0.13. The implementation tree is unchanged from
the tested revision; PR-head CI and reviews are recorded on the PR.

All instance roots, config, state, certificates and executable artifacts are
created in a fresh temporary directory outside any existing instance. The
existing command test executable registers the fake agent and exposes its
`daemon ROOT` entrypoint, which calls the actual CLI handler as
`run(["run", "--root", ROOT], ...)`; it does not replace dashboard startup.
No thread is started and no real chat driver is configured. Every successful
bind is to `127.0.0.1` on a port allocated by the OS. The rejected wildcard
addresses are configuration input only, never successful public listeners.
Only child processes created by the procedure are stopped.

## Existing focused checks

Run at the tested revision, with caching disabled:

```sh
GOMAXPROCS=4 go test -count=1 -v ./internal/dashboard \
  -run '^(TestListenersRefuseWhatTheyCannotServe|TestTheWebListenerOverTLS|TestBehindAProxy)$'
GOMAXPROCS=4 go test -count=1 -v ./cmd/hataori \
  -run '^(TestDaemonRefusesAnOpenDashboard|TestSignInThroughTheDaemon)$'
```

Actual result on Linux, 2026-12-06 UTC: **PASS**, all five named tests ran,
none skipped. The dashboard package took 0.092s; the command package 0.373s.
The refusal test covers invalid listener/URL/proxy combinations and proves
that an already-opened local listener is released if web startup fails.
TLS and proxy tests use real loopback sockets, disposable TLS and synthetic
control responses. They do not prove public certificate trust or deployment.

## Disposable daemon observations

The following one-shot observation runs the existing daemon entrypoint in a
child process. It adds the daemon-level TLS file loading, CLI result and
listener cleanup observations that the isolated dashboard tests alone do not
supply. It is not a replacement test suite or a runtime change. No missing
regression check or implementation defect was found.

`L` and `W` below are distinct ephemeral `127.0.0.1` addresses. TLS files are
fresh local fixtures; the client trusts only the generated test certificate.
The proxy is an actual HTTPS server on ephemeral loopback, forwarding HTTP to
`W` with the synthetic `Host: dash.example.test`. That name is never resolved
or contacted. A configured proxy is named by its source IP, not a DNS name.

| Case | Dashboard configuration | Expected | Actual |
|---|---|---|---|
| `loopback` | `listen: L` | Run remains alive; CLI sign-in and fixture reads succeed | **PASS**: page, session, scopes and threads HTTP 200; sign-in exit 0 |
| `tls` | `web.listen: W`, `tls_cert: cert.pem`, `tls_key: key.pem` | Same, with a real TLS handshake verified against the fixture CA | **PASS**: HTTP 200 over TLS; sign-in exit 0 |
| `proxy` | `web.listen: W`, `proxy: 127.0.0.1`, `url: https://dash.example.test` | Same, through the HTTPS proxy | **PASS**: HTTP 200 through proxy; sign-in exit 0 |
| `open-local` | `listen: 0.0.0.0:0` | Refuse non-loopback local listener, naming `dashboard.listen` | **PASS**: exit 1, specific reason below, no serving dashboard |
| `unprotected-web` | `listen: L`, `web.listen: 0.0.0.0:0`, no TLS/proxy | Refuse web listener, naming missing TLS/proxy protection; release `L` | **PASS**: exit 1, specific reason below, no serving dashboard |
| `tls-no-key` | `listen: L`, TLS web config without `tls_key` | Refuse incomplete certificate/key pair | **PASS**: exit 1, specific reason below, no serving dashboard |
| `tls-bad-pem` | `listen: L`, TLS web config with invalid certificate bytes | Refuse loading malformed PEM | **PASS**: exit 1, specific reason below, no serving dashboard |
| `proxy-no-url` | `listen: L`, proxy web config without `url` | Refuse unnamed HTTPS address; release `L` | **PASS**: exit 1, specific reason below, no serving dashboard |
| `proxy-bad-ip` | `listen: L`, proxy web config with `proxy: proxy.example.test` | Refuse non-IP proxy setting; release `L` | **PASS**: exit 1, specific reason below, no serving dashboard |
| `proxy-remote-cleartext` | `listen: L`, `web.listen: 0.0.0.0:0`, `proxy: 192.0.2.1`, synthetic HTTPS URL | Refuse cleartext backend across a network hop; release `L` | **PASS**: exit 1, specific reason below, no serving dashboard |

In each successful case the signed-in scope list contained exactly
`fixture-scope` and the thread list was `[]`; these are the disposable
instance's data, not a real instance or mocked HTTP response. The daemon was
still alive when those assertions passed. The test executable's daemon entry
uses a background context, so deliberate SIGTERM cleanup produces Python
return code `-15`, not a claimed graceful CLI exit 0. Ports were closed after
cleanup. All failing processes returned on their own with exit 1; none logged
`dashboard listens`, and connection attempts to the known local/web fixture
ports failed. No session or agent child was launched.

### Executable reproduction

Run from the checkout at the tested revision with Go, Python 3 and OpenSSL on
PATH. The code creates and removes only its own temporary tree. The temporary
port reservation is released before the daemon binds; a competing bind makes
the observation fail rather than count as a pass. No fixed service port is
used. Certificate keys and sign-in/session credentials stay in temporary
files or memory and are never printed. `signin --web` explicitly selects the
TLS/proxy listener. On an assertion failure, treat the case as **FAIL** and
inspect it; do not substitute a skip or extend the readiness deadline.

```sh
python3 - <<'PY'
import http.client
import http.server
import json
import os
from pathlib import Path
import shutil
import socket
import ssl
import subprocess
import tempfile
import threading
import time
import urllib.parse


def free_address():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()


def closed(address):
    with socket.socket() as sock:
        sock.settimeout(1)
        assert sock.connect_ex(address) != 0, 'listener still accepts'


def get(address, path, host, auth='', context=None):
    cls = http.client.HTTPSConnection if context else http.client.HTTPConnection
    extra = {'context': context} if context else {}
    connection = cls(*address, timeout=2, **extra)
    try:
        headers = {'Host': host}
        if auth:
            headers['Authorization'] = auth
        connection.request('GET', path, headers=headers)
        response = connection.getresponse()
        return response.status, response.read()
    finally:
        connection.close()


with tempfile.TemporaryDirectory(prefix='hataori-listener-evidence-') as directory:
    base = Path(directory)
    binary = base / 'hataori.test'
    env = dict(os.environ, GOMAXPROCS='4')
    subprocess.run(['go', 'test', '-c', '-o', str(binary), './cmd/hataori'],
                   env=env, check=True)
    cert, key = base / 'cert.pem', base / 'key.pem'
    subprocess.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes',
                    '-days', '1', '-subj', '/CN=localhost',
                    '-addext', 'subjectAltName=IP:127.0.0.1,DNS:localhost',
                    '-keyout', str(key), '-out', str(cert)],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    client_tls = ssl.create_default_context(cafile=str(cert))
    server_tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    server_tls.load_cert_chain(cert, key)

    cases = [
        ('loopback', None), ('tls', None), ('proxy', None),
        ('open-local', 'not a loopback address'),
        ('unprotected-web', 'served neither with TLS'),
        ('tls-no-key', 'go together: give both or neither'),
        ('tls-bad-pem', 'failed to find any PEM data in certificate input'),
        ('proxy-no-url', 'missing: name the https address'),
        ('proxy-bad-ip', 'not an IP address'),
        ('proxy-remote-cleartext', 'on another machine'),
    ]
    for name, reason in cases:
        root = base / name
        config = root / 'config'
        config.mkdir(parents=True, mode=0o700)
        shutil.copyfile(cert, config / 'cert.pem')
        shutil.copyfile(key, config / 'key.pem')
        (config / 'key.pem').chmod(0o600)
        local, web = free_address(), free_address()
        local_text, web_text = '%s:%d' % local, '%s:%d' % web
        tls_web = {'listen': web_text, 'tls_cert': 'cert.pem', 'tls_key': 'key.pem'}
        proxy_web = {'listen': web_text, 'proxy': '127.0.0.1',
                     'url': 'https://dash.example.test'}
        dashboard = {'listen': local_text}
        proxy = None
        thread = None
        if name == 'tls':
            dashboard = {'web': tls_web}
        elif name == 'proxy':
            class Proxy(http.server.BaseHTTPRequestHandler):
                def do_GET(self):
                    status, body = get(web, self.path, self.headers['Host'],
                                       self.headers.get('Authorization', ''))
                    self.send_response(status)
                    self.send_header('Content-Length', str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)

                def log_message(self, *_):
                    pass

            proxy = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Proxy)
            proxy.socket = server_tls.wrap_socket(proxy.socket, server_side=True)
            thread = threading.Thread(target=proxy.serve_forever)
            thread.start()
            dashboard = {'web': proxy_web}
        elif name == 'open-local':
            dashboard = {'listen': '0.0.0.0:0'}
        elif name == 'unprotected-web':
            dashboard['web'] = {'listen': '0.0.0.0:0'}
        elif name.startswith('tls-'):
            dashboard['web'] = tls_web
            if name == 'tls-no-key':
                del tls_web['tls_key']
            else:
                (config / 'cert.pem').write_text('invalid local certificate fixture\n')
        elif name.startswith('proxy-'):
            dashboard['web'] = proxy_web
            if name == 'proxy-no-url':
                del proxy_web['url']
            elif name == 'proxy-bad-ip':
                proxy_web['proxy'] = 'proxy.example.test'
            else:
                proxy_web.update(listen='0.0.0.0:0', proxy='192.0.2.1')
        cfg = {'owner': 'owner', 'trigger': '!go', 'idle': '1h',
               'scopes': [{'key': 'fixture-scope', 'client': 'chat', 'enabled': True}],
               'adapters': {'fake': {'command': [str(binary), 'fake']}},
               'dashboard': dashboard}
        path = config / 'hataori.json'
        path.write_text(json.dumps(cfg))
        path.chmod(0o600)
        log_path = root / 'daemon.log'
        with log_path.open('wb') as log:
            process = subprocess.Popen([str(binary), 'daemon', str(root)],
                                       stdout=log, stderr=log, env=env)
            try:
                if reason:
                    code = process.wait(timeout=10)
                    logged = log_path.read_text()
                    assert code == 1, (name, code)
                    assert reason in logged, (name, logged.replace(str(root), '<fixture>'))
                    assert 'dashboard listens' not in logged, name
                    closed(local)
                    closed(web)
                    error = next(line for line in logged.splitlines()
                                 if line.startswith('hataori: '))
                    print(name + ': PASS; exit=1; no serving dashboard; ' + error)
                    continue
                address = local if name == 'loopback' else web
                host = '%s:%d' % address
                context = client_tls if name in ('tls', 'proxy') else None
                if proxy:
                    address = proxy.server_address
                    host = 'dash.example.test'
                deadline = time.monotonic() + 10
                while True:
                    assert process.poll() is None, name + ': daemon exited'
                    try:
                        status, _ = get(web if proxy else address, '/', host,
                                        context=None if proxy else context)
                        if status == 200:
                            break
                    except (OSError, http.client.HTTPException):
                        pass
                    assert time.monotonic() < deadline, name + ': startup timed out'
                    time.sleep(0.01)
                assert get(address, '/', host, context=context)[0] == 200
                signed = subprocess.run([str(binary), 'signin', '--root', str(root)] +
                                        ([] if name == 'loopback' else ['--web']),
                                        capture_output=True, text=True, timeout=10,
                                        env=env, check=True)
                link = urllib.parse.urlsplit(json.loads(signed.stdout)['link'])
                token = urllib.parse.parse_qs(link.fragment)['t'][0]
                status, body = get(address, '/api/session', host, 'Link ' + token, context)
                assert status == 200, (name, status)
                session = json.loads(body)['session']
                status, body = get(address, '/api/scopes', host, 'Bearer ' + session, context)
                assert status == 200, (name, status)
                scopes = json.loads(body)
                assert len(scopes) == 1 and scopes[0]['key'] == 'fixture-scope', scopes
                status, body = get(address, '/api/threads', host, 'Bearer ' + session, context)
                assert status == 200 and json.loads(body) == [], (name, status, body)
                assert process.poll() is None
                print(name + ': PASS; daemon running; signin exit=0; '
                      'page/session/scopes/threads=200; fixture-scope only; threads=[]')
            finally:
                if process.poll() is None:
                    process.terminate()
                    process.wait(timeout=10)
                    print(name + ': owned child stopped with SIGTERM; result=' + str(process.returncode))
                if proxy:
                    proxy.shutdown()
                    proxy.server_close()
                    thread.join(timeout=10)
                    assert not thread.is_alive()
                closed(local)
                closed(web)
PY
```

### Sanitized observed output

The complete successful observation exited 0. Random ports, temporary paths,
TLS private keys, sign-in links and bearer credentials are not included:

```text
loopback: PASS; daemon running; signin exit=0; page/session/scopes/threads=200; fixture-scope only; threads=[]
loopback: owned child stopped with SIGTERM; result=-15
tls: PASS; daemon running; signin exit=0; page/session/scopes/threads=200; fixture-scope only; threads=[]
tls: owned child stopped with SIGTERM; result=-15
proxy: PASS; daemon running; signin exit=0; page/session/scopes/threads=200; fixture-scope only; threads=[]
proxy: owned child stopped with SIGTERM; result=-15
open-local: PASS; exit=1; no serving dashboard; hataori: config: key "dashboard.listen": "0.0.0.0:0" is not a loopback address: the loopback listener serves this machine and ports forwarded to it over SSH; an address others reach is the web listener ("dashboard.web"), served over HTTPS
unprotected-web: PASS; exit=1; no serving dashboard; hataori: config: key "dashboard.web.listen": the web listener on "0.0.0.0:0" is served neither with TLS ("dashboard.web.tls_cert" and "dashboard.web.tls_key") nor behind a reverse proxy ("dashboard.web.proxy"): it would send sign-in links and sessions in the clear
tls-no-key: PASS; exit=1; no serving dashboard; hataori: config: keys "dashboard.web.tls_cert" and "dashboard.web.tls_key" go together: give both or neither
tls-bad-pem: PASS; exit=1; no serving dashboard; hataori: config: keys "dashboard.web.tls_cert" and "dashboard.web.tls_key": tls: failed to find any PEM data in certificate input
proxy-no-url: PASS; exit=1; no serving dashboard; hataori: config: key "dashboard.web.url": missing: name the https address the reverse proxy serves the dashboard at
proxy-bad-ip: PASS; exit=1; no serving dashboard; hataori: config: key "dashboard.web.proxy": "proxy.example.test" is not an IP address: name the address the reverse proxy connects from
proxy-remote-cleartext: PASS; exit=1; no serving dashboard; hataori: config: key "dashboard.web.listen": "0.0.0.0:0" is not a loopback address: a reverse proxy ("dashboard.web.proxy") on another machine would get sign-in links and sessions in the clear; listen on loopback with the proxy on this machine, or serve with TLS ("dashboard.web.tls_cert" and "dashboard.web.tls_key")
```

The direct TLS connection and HTTPS proxy are local fixture boundaries, not
public interfaces or publicly trusted certificates. Non-loopback success,
real reverse-proxy deployment, macOS execution, provider login, real agent
turns, chat delivery, browser authorization and real-device acceptance are
**not proved** here. The non-loopback startup refusal above is **PASS**, not a
mocked or skipped network boundary. The other parts of Appendix E's first
bullet remain separate acceptance work.

## Review and landing gates

The exact final PR head requires Codex review and, because this record is
Codex-authored, Claude review. CI filtering and skipped OS jobs must be
reported as such; a skipped job is not an executed platform test. The landing
owner retains the repository's merge-result and actual-main gates.
