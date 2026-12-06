# Channel-name startup history: accepted recorded-history contract

Issue #1174 / PR #1224 uses option (a), selected in the
[maintainer decision](https://github.com/yousan/hataori/issues/1174#issuecomment-7448875828)
on 2026-12-06. The same decision applies to #1175. It supersedes the earlier
requirement to refuse returns even when an intermediate startup left no record.
The decision does not clear implementation, privacy/authority, mandatory Claude,
composition or integration review gates.

## Availability and persistence

Ordinary worker recovery must not wait for a display-name witness to commit.
The existing bounded source-journal observation is optional: failure disables
the editor for that Core, while configured/chat fallback and ordinary recovery
remain available. There is no guaranteed per-start witness or new recovery
dependency. Healthy unchanged-source restarts preserve the saved label and
version. Option (b), expiry on every restart, is rejected.

The journal records configured scope existence, client, name and owner using
fresh random generations for observed changes; removed scopes keep tombstones.
It commits separately from label reads, validation and writes. Returning to an
earlier source after a successfully recorded intermediate source cannot revive
its old override or version. Reads and writes compare the cached generation and
current fingerprint transactionally. An initialized superseded Core cannot
reclaim a newer generation; API requests cannot initialize an unstarted Core.
A failed observation is not retried by requests.

| History | Required result at final A |
| --- | --- |
| A saves L/V, stops, A restarts with unchanged source | Preserve L/V |
| A saves L/V, B records a changed source/owner, A restarts | Retire L/V; reject stale saves |
| B records its source but optional label-value storage fails | Recovery continues; returning A still retires L/V |
| B's source write fails and leaves no durable record, then A restarts | Recovery continues; A may return L/V |
| A's cached Core accesses a successfully superseded generation | Refuse; never re-observe into authority |

## Deliberate missing-history case

Compare healthy A-stop/A-start with A-stop/B-start/A-start where B has a
changed configured name or owner but its source write fails without durable
effects. At the final A, configuration and durable inputs are identical in both
histories. Under option (a), returning A may expose the original label and
version, including the original CAS token. This limitation is accepted because
a display label must not reduce worker availability. It is not described as
refusal of an unrecorded source return. A transient SQLite write failure can
produce the same history; permanent damage is not required.

`TestChannelNameRecordedAndUnrecordedStartupReturn` exercises both names and
owners with identical synthetic A-B-A histories. A SQLite trigger fails only the
intermediate journal write, leaving ordinary worker tables usable. The test
checks that pending fake work recovers, B has no usable editor after failure,
and returning A has exactly the saved label/version. With successful B
observation, the same test instead requires retirement and stale-save refusal.
Existing close/reopen tests separately preserve healthy restart labels. No live
service, provider, host configuration or production data is used.
