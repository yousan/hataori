# Chat outbox row lookups with retained history (#2552)

Parent: [#2541](https://github.com/yousan/hataori/issues/2541).
This is a measurement of unchanged code on synthetic data. It does not
identify the cause of #2541 and changes no query, index, migration or
connection setting.

## What was measured

The sender's three lookups in `internal/chat/outbox.go`:

| Lookup | Query (abridged) | Called |
|---|---|---|
| `state` | `... WHERE client = ? AND channel = ? AND thread = ? AND event = ? AND part = ?` | per reply, edit, delete and lamp target; its error is the `chat outbox: reading a row` log line |
| `pendingRows` | `... WHERE client = ? AND channel = ? AND thread = ? AND state = 'pending' ORDER BY event, part` | per conversation drain, each pass |
| `pendingConvs` | `SELECT DISTINCT channel, thread ... WHERE client = ? AND state = 'pending'` | per sender wake or retry tick |

`chat_outbox` has two indexes: the `UNIQUE (client, event, link, part)`
autoindex and `chat_outbox_pending (client, channel, thread, id) WHERE
state = 'pending'`. The store holds one open connection
(`SetMaxOpenConns(1)`), and nothing runs `ANALYZE`, so the planner has no
table statistics.

The fixture (`internal/chat/retained_outbox_benchmark_test.go`) is built in
a temporary store, closed and opened again before any lookup. Each size N
is N retained rows, three parts per event, spread round robin over
`max(4, N/200)` conversations. One event in five belongs to another front
end, half of those still pending; the rest belong to the measured front
end, 80 % sent, 10 % dropped, 10 % cancelled, none pending. A fixed set of
17 rows (pending, sent, dropped and cancelled rows of the target, and the
same keys in a sibling thread, another channel and another client) sits in
the middle of the table.

## Commands

```sh
# Correctness of the lookups, the cancelled-context check and the query copies
go test ./internal/chat/ -run TestRetainedOutbox -count=1

# Default benchmark sizes (1,000 and 10,000 rows); -v prints the query plans
go test ./internal/chat/ -run '^$' -bench BenchmarkRetainedOutboxLookups -count=1 -v

# Larger, opt-in sizes
HATAORI_OUTBOX_BENCH_SIZES=1000,10000,50000,100000,185280 \
  go test ./internal/chat/ -run '^$' -bench BenchmarkRetainedOutboxLookups -benchtime=20x -count=1 -v
```

185,280 is the `chat_outbox` row count reported in #2541; the rows here are
synthetic and only that count is taken from the report.

## Results

Revision `a56d9bdc714a`, go1.27.4 linux/amd64, `modernc.org/sqlite`
v1.62.0, 8-core desktop CPU, `GOMAXPROCS=4`, `-benchtime=20x`. Times are
per lookup, serial runs (one goroutine, so no connection waits).

| History rows | `state` hit | `state` miss | `pendingRows` | `pendingConvs` |
|---:|---:|---:|---:|---:|
| 1,000 | 36 µs | 36 µs | 0.43 ms | 30 µs |
| 10,000 | 53 µs | 36 µs | 5.7 ms | 48 µs |
| 50,000 | 77 µs | 96 µs | 28 ms | 30 µs |
| 100,000 | 70 µs | 59 µs | 49 ms | 31 µs |
| 185,280 | 46 µs | 46 µs | 104 ms | 33 µs |

Allocations do not depend on the size: `state` 1,176 B / 38 allocs (hit),
1,096 B / 30 (miss); `pendingRows` ~5.4 KB / 75 for its five rows;
`pendingConvs` 1,032 B / 35.

The query plans, the same at every size:

```
state:        SEARCH chat_outbox USING INDEX sqlite_autoindex_chat_outbox_1 (client=? AND event=?)
pendingRows:  SEARCH chat_outbox USING INDEX sqlite_autoindex_chat_outbox_1 (client=?); USE TEMP B-TREE FOR LAST TERM OF ORDER BY
pendingConvs: SEARCH chat_outbox USING COVERING INDEX chat_outbox_pending (client=?)
```

`pendingRows` does not use the partial pending index. It walks every row of
the client in the autoindex, in event order, and checks channel, thread and
state on each, so its time grows with the client's retained history,
pending or not: about 0.55 µs per retained row here. `state` and
`pendingConvs` stay flat.

The parallel runs (four goroutines on the one connection) report about one
connection wait per lookup (`conn-waits/op` 0.95) with a mean wait of 2.5
to 7 times the serial lookup time (for `pendingRows` at 185,280 rows:
263 ms `conn-wait-ns/op` against 104 ms serial). There the time a caller spends is
mostly waiting for the connection, and the wait grows with what the holder
runs. A cheap `state` lookup queued behind such a holder waits as long as
the holder's query takes.

`TestRetainedOutboxCancelledContext` shows that `state`, `pendingRows`,
`pendingConvs` and `Run` with an already-cancelled context return
`context.Canceled` without waiting, also while another holder has the
only connection, post nothing and change no row.

## Remaining unknowns

- Whether the production database's plans match these: its statistics,
  row distribution (how many rows per client, how many still pending) and
  page cache differ, and none of it was read for this note.
- Whether `pendingRows` is what held the connection in #2541. Its cost per
  call here, about 0.1 s at the reported row count, is far below the
  minutes of the report; a sender that calls it in a loop, once per
  pass and per conversation, multiplies it, but how often it ran there is
  unknown.
- The other large tables in the report (`session_reads`, `events`,
  `session_read_proofs`) and the startup reads; #2553 measures the
  retained-read side.
- The other `chat_outbox` queries of the sender (`postKey`, the
  `json_extract` lookups of cards, edits and lamps, `cardBehind`), which
  this cut does not measure.

## After the fix (#2541)

`pendingRows` now names the partial index (`INDEXED BY chat_outbox_pending`)
and sorts its few pending rows; `TestRetainedOutboxPendingRowsPlan` keeps
that plan. No schema, migration or connection setting changed.

```
pendingRows:  SEARCH chat_outbox USING INDEX chat_outbox_pending (client=? AND channel=? AND thread=?); USE TEMP B-TREE FOR ORDER BY
```

Same commands and machine class as above, `-benchtime=20x`, serial:

| History rows | `pendingRows` before | `pendingRows` after |
|---:|---:|---:|
| 10,000 | 5.7 ms | 0.14 ms |
| 185,280 | 104 ms | 0.12 ms |

Its time no longer grows with the client's retained history, so a drain
pass holds the only connection for well under a millisecond per
conversation, and the control socket and `state` lookups queued behind it
wait about as long.
