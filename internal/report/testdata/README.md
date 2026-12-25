# Failure reason captures

These files contain no deployment data or configuration.

- `confined-refusal.txt`: the exact real failure published in issue #1200,
  copied from that issue's code block, including the resume/runner prefixes.
- `confined-version-refusal.txt`: the message of `agent.UnverifiedVersionError`
  for an installed CLI at another version, exactly as that type's `Error()`
  formats it (issue #1213) behind the resume/runner prefixes. It is produced
  from the real formatter, not copied from a deployment.
- `subscription-unavailable.txt`: `last_assistant_message` extracted verbatim
  from the existing capture
  `internal/agent/claudecode/testdata/2.1.332/subscription_unavailable/StopFailure.json`.
  The original capture and its provenance remain beside that fixture.
- `missing-repository.txt` and `absolute-path.txt`: actual errors returned by
  hataori's workspace maker/address validator on 2026-12-01, using a newly
  created empty directory and a missing local repository. Only the random
  temporary directory was normalized to `/tmp/report-capture`. No network,
  agent, chat server, existing instance or production state was used.

Reproduce the latter captures from the repository root:

```sh
go run internal/report/testdata/capture.go > internal/report/testdata/missing-repository.txt
```

The helper leaves its newly created disposable directory for inspection; it
does not recursively remove any directory.

`clone-exit.txt` is the normalized real failure from
[issue #1350](https://github.com/yousan/hataori/issues/1350)'s recorded-reason
table (`start: workspace: git clone <url> failed: signal: terminated`, produced
by `internal/workspace`). The repository was recorded as the placeholder
`<url>`; here it is the stand-in `https://example.com/owner/repo.git`. No
production access or new capture was performed for #1360. The other signal
names, the `exit status` forms, other repository shapes and every rejected tail
in `clone_exit_test.go` are generated invariants and adversarial controls, not
additional real captures.

`clone-refusals.txt` holds what `internal/workspace` really returned on
2026-12-25 (git 2.43.0) for five repositories that cannot be reached, as the core
reports a failed start: a server that asks for credentials, one that refuses
them, one without the repository, a missing local repository, and an ssh address
without ssh. The server is on loopback and nothing left the machine; only the
random directory and the server's address were normalized. Reproduce it with:

```sh
go run internal/report/testdata/capture_clone.go > internal/report/testdata/clone-refusals.txt
```

The synthetic adversarial strings in `scrub_test.go` supplement these real
captures; they are not presented as captured agent or service output.

## Host-still-running resume failure

`host-timeout.txt` is the normalized real failure from
[issue #1350](https://github.com/yousan/hataori/issues/1350)'s recorded-reason
table (`resume: runner: session <n>: its host is still running after <duration>`,
produced by `internal/runner`). The issue recorded the number and duration as
placeholders; here they are the stand-ins `1` and `10s`, the runner's default
wait for the host to end. No production access or new capture was performed for
#1359. The other durations, the `start` variant, and every rejected form in
`host_timeout_test.go` are generated invariants and adversarial controls, not
additional real captures.

## The six recorded forms

`recorded_forms_test.go` reads one capture per start/resume failure form that
[issue #1350](https://github.com/yousan/hataori/issues/1350) recorded on a real
instance and checks that none of them becomes `<redacted>`. Besides the files
described above (`confined-refusal.txt`, `settings-required.txt`,
`host-timeout.txt`, `clone-exit.txt`), `blocked-at-start.txt` and
`cannot-resume.txt` are the two plain reasons from the same table, copied as
recorded. No production access or new capture was performed for #1350.
