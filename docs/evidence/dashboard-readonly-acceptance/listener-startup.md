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

The executable reproduction and observed CLI results are being recorded in
this draft. This section is not yet acceptance evidence.

## Review and landing gates

The exact final PR head requires Codex review and, because this record is
Codex-authored, Claude review. CI filtering and skipped OS jobs must be
reported as such; a skipped job is not an executed platform test. The landing
owner retains the repository's merge-result and actual-main gates.
