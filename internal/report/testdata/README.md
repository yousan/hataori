# Failure reason captures

These files contain no deployment data or configuration.

- `confined-refusal.txt`: the exact real failure published in issue #1200,
  copied from that issue's code block, including the resume/runner prefixes.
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

The synthetic adversarial strings in `scrub_test.go` supplement these real
captures; they are not presented as captured agent or service output.

## Clone failure that ended with a signal

`clone-exit.txt` is the normalized real failure from
[issue #1350](https://github.com/yousan/hataori/issues/1350)'s recorded-reason
table (`start: workspace: git clone <url> failed: signal: terminated`, produced
by `internal/workspace`). The repository was recorded as the placeholder
`<url>`; here it is the stand-in `https://example.com/owner/repo.git`. No
production access or new capture was performed for #1360. The other signal
names, the `exit status` forms, other repository shapes and every rejected tail
in `clone_exit_test.go` are generated invariants and adversarial controls, not
additional real captures.
