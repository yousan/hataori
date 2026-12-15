# Retained-read reconstruction diagnostic (#2553)

This independently runnable synthetic measurement is part of #2541. It changes
no runner, store, schema or connection-pool behavior and does not identify or fix
the production cause.

## Reproduction

Baseline: merged main `a56d9bdc714a0bb9968c59124981d8a9e9202e84`,
2026-12-15; Go 1.27.4, modernc.org/sqlite v1.62.0, Linux amd64.

```sh
GOMAXPROCS=4 go test ./internal/runner -run '^TestRetainedReads' -count=1 -v
GOMAXPROCS=4 go test ./internal/runner -run '^$' \
  -bench '^BenchmarkRetainedReads$' -benchmem -benchtime=3x -count=3
```

The normal reopened-store test uses 0 or 20 selected rows and 0, 40 or 60
unrelated rows. Three sessions have two file-offset rows each. Each selected
ten-row block returns four ranges (log, two files, screen), with distinct proofs
on two of them and absent proofs on the other two. Six rows are excluded by
starts, limits or an unfollowed path. Unrelated sessions reuse sequence numbers
and have proofs on every row. Descending insertion order disagrees with sequence
order. Accepted ranges include exact start/end boundaries. Expected ranges and
proof identities are checked after closing/reopening the store, including the
case where only unrelated reads exist.

Benchmarks independently vary selected ranges (10, 1,000, 100,000) and unrelated
ranges (0, 2,000, 200,000 across two sessions). They report those counts, total
range rows, proof rows and file rows along with time/allocations. Setup,
migrations, inserts, reopen, correctness checks and EXPLAIN run outside the
timer. Only explicit `-bench` execution creates large fixtures; ordinary tests
have no timing threshold.

## Observed plans

The test embeds the compiled method's source and extracts its two literal
queries, so EXPLAIN uses the actual `storedReads` SQL rather than a duplicate.
`TestRetainedReadsQueryPlans -v` records both queries and their plans:

```text
SEARCH session_files USING INDEX sqlite_autoindex_session_files_1 (session_id=?)
SEARCH r USING INDEX sqlite_autoindex_session_reads_1 (session_id=?)
SEARCH p USING INDEX sqlite_autoindex_session_read_proofs_1 (session_id=? AND n=?) LEFT-JOIN
```

The composite primary keys support selected-session access and each proof
lookup; this fixture shows neither a full retained-history scan nor a temporary
sort. Offset filtering happens in Go after fetching the selected session's rows,
so even excluded selected rows contribute to reconstruction work.

## Timings and negative controls

Measured test/benchmark revision:
`17df7402e33c921a9e3440144d86d0f10b4d9e6c` (only this record is updated
after measurement). The commands above passed. Each benchmark sample measures
three reads; the table shows the median of three samples. All six sizes produced
the plans above. Every fixture has three sessions and six file rows; total read
rows are selected plus unrelated, and proof rows are selected/2 plus unrelated.

| Selected rows | Unrelated rows | Median ms/op | Range ms/op | Median B/op | Allocs/op |
|---:|---:|---:|---:|---:|---:|
| 10 | 0 | 0.204 | 0.149–0.225 | 4,240 | 104 |
| 10 | 2,000 | 0.183 | 0.129–0.184 | 4,240 | 104 |
| 10 | 200,000 | 0.136 | 0.114–0.173 | 4,240 | 104 |
| 1,000 | 0 | 3.796 | 3.341–5.593 | 309,730 | 5,457 |
| 100,000 | 0 | 402.816 | 377.180–410.578 | 38,814,061 | 540,072 |
| 1,000 | 200,000 | 2.909 | 2.882–4.890 | 309,730 | 5,457 |

Increasing selected history increased time and allocations. Increasing unrelated
history at fixed selected size did not show a comparable increase in this small
sample. The timing spread and shared execution environment preclude interpreting
the lower large-history samples as an improvement. These observations fit the
indexed selected-session plan; they do not rule out costs outside this method.

As negative controls, each of these temporary, individually applied mutations
to `storedReads` made the named `TestRetainedReadsReopened` fail under
`GOMAXPROCS=4 go test ./internal/runner -run '^TestRetainedReadsReopened$' -count=1`:

- Replace `WHERE r.session_id = ?` with `WHERE ? = 2`.
- Reverse `ORDER BY r.n` to `ORDER BY r.n DESC`.
- Relax `rd.end > limit` to `rd.end > limit + 1000`.
- Drop `p.session_id=r.session_id AND` from the proof join.
- Replace the join's `p.n=r.n` with `p.n=r.n+1`.

The original runner source was restored after each probe; no mutation is part of
the change. The final normal tests and neighboring warm/read-range/attribution
replay tests passed. `gofmt -l .` printed nothing and `go vet ./...` passed.
No local full-suite run was performed.

## Limitations

These disposable databases contain only deterministic synthetic metadata, not
provider transcripts or live state. Timed reads follow a correctness read and
EXPLAIN, so they are warmed repeated reconstruction, not cold startup or store
opening. There is no competing connection holder, concurrent outbox work,
fragmented long-lived database, real transcript I/O or codec replay. The store's
existing single-connection limit is unchanged. A fast or slow result cannot
establish #2541's production query/holder, startup latency or outbox cause. The
parent remains open for causal diagnosis and the evidence-supported repair.
