# Channel-name startup history: bounded design and counterexample

Issue #1174 / PR #1224 remains draft and incomplete. Healthy restart persistence,
stale source/owner-return refusal and ordinary recovery during optional label
failures are accepted requirements. This document neither changes those
requirements nor activates a new startup dependency.

## Independent durable-start candidate

Let W be a durable, linearizable startup register, independent of the optional
label-value and source-journal tables. Registering a startup atomically returns
`previousBoot` and a fresh `currentBoot`. J records each scope's fingerprint,
random generation and `lastBoot`. Configured scope existence, client, name and
current owner participate in the fingerprint; removed scopes retain tombstones.

Before exposing label operations, a new Core acquires its boot once. Its source
observation transaction must fence W.currentBoot against that cached boot, too,
so a delayed superseded startup cannot overwrite a newer observation. It
preserves a generation only when J.lastBoot equals previousBoot
and the fingerprint is unchanged. Otherwise it rotates the generation, including
all scopes whose history is uncertain. It then commits J.lastBoot=currentBoot
separately from value reads, validation and writes. A failed observation leaves
only label operations unavailable; ordinary recovery continues.
W admission would need the ordinary durability/lock policy, not the short
optional-label observation timeout. Its timeout and failure behavior remain part
of the proposed availability decision, not a new one-second startup guarantee.

Every label read/save transaction must check W.currentBoot equals the Core's
cached boot, plus the cached J generation and current fingerprint, in the same
serialization boundary as the value read/CAS. W registration must serialize
against those transactions too. A shared database transaction can provide that
boundary; a read of an independent marker file cannot. An old Core never
registers another boot or silently re-acquires a newer generation.

| History | Durable evidence at next A | Required result |
| --- | --- | --- |
| Healthy A then A | J.lastBoot equals W.previousBoot; source unchanged | Preserve label and generation |
| A then B, W commits but J fails, then A | J.lastBoot differs from W.previousBoot | Rotate; configured/chat fallback; reject old version |
| A then B then A with successful observations | Changed source generations remain retired | No old override or version revival |
| Old Core A or B after another startup | Cached boot differs from W.currentBoot | Refuse; never re-observe into authority |
| Value table unavailable | W/J remain independent; explicit value operation fails | Preserve ordinary recovery and scope fallback |
| J unavailable | W still records the startup; editor unavailable | Preserve ordinary recovery; next healthy observation detects gap |
| W unavailable, J usable | No valid current boot was acquired | Do not stamp J.lastBoot or preserve a label as if history were proved; remain unavailable |

This protocol covers an unrecorded J observation only when W reliably records
the intervening startup. It is a design, not implemented or accepted runtime
evidence. The source-only WIP currently has J and cached generation fencing,
not a guaranteed W.

## Smallest remaining counterexample

Start with A and a saved label L/version V. Compare:

1. Healthy: A stops, then A starts again.
2. Failed intermediate startup: A stops; B loads a changed source or owner;
   both its W registration and J observation fail without durable effects;
   ordinary recovery has no pending work and succeeds; B exits; A starts again.

At the final A, current configuration and every durable input are identical.
Healthy persistence requires returning L in history 1. Source-return protection
requires refusing L/V in history 2. Random boot IDs cannot distinguish the two
histories. A bounded timeout and lifetime-only disablement leave the same gap.
Retrying an initially failed, unregistered Core later is not an ordering proof:
a newer Core may already have activated the source. Without a durable startup
fence, the old retry can overwrite the newer observation. A retry policy cannot
replace W or the accepted old-Core refusal contract. Bounded attempts can also
fail under transient lock contention, so the counterexample does not require
permanent table damage.

The existing source supplies no guaranteed per-start record: instance opening
locks an existing file without writing a boot identity; a schema-current store
opening reads the schema and sets WAL mode; startup steps run once; machine
bindings and installation identity are stable; local-only reconnect/recovery
can have no work. None proves B occurred. This conclusion uses repository
source and synthetic fixtures only.

The actual WIP regression reproduces the journal-only case: save L at A, make
only J unavailable, observe B and successfully recover pending fake work,
restore J, then construct A again. Extending the ordinary-failure regression's
returned-A assertion to J makes it fail with the original L/version. No live
instance, configuration, provider or host inspection is involved.

## Proposed visible tradeoff, not authorization

Both persistence and refusal require a startup witness that cannot be missed.
One concrete proposal is to make successful independent W registration a
precondition for startup: when W cannot commit, ordinary worker recovery waits
too. Healthy restarts retain labels, and label-value/J failures still preserve
recovery when W succeeds. However W-table-specific failure can occur while
ordinary worker tables remain usable, so this adds a real availability cost.
It is not availability-neutral and is not authorized or implemented here.

Alternatively, a separately approved existing trusted producer would have to
guarantee an equivalent durable startup sequence and transactional fencing.
No such producer has been identified within the current authority boundary.
Expiring all overrides on every restart and weakening refusal to successfully
recorded observations are explicitly rejected. There is therefore no complete
candidate under the currently available durable evidence. The exact owner
decision is whether to authorize a guaranteed startup witness and its failure
behavior; an independent journal alone is insufficient. Desktop composition,
independent implementation/authority and explicit Claude reviews, final-head
full CI and actual-main CI/closure remain separate holds.
