# Coordinator boundary

This is the #1466 core child of #1463. It is deliberately unconnected to daemon
configuration, schedulers, adapters and launches. `NewCoordinator` receives
operator policy and trusted storage; only its owner may invoke policy setters.
There is no requester, protocol, dashboard or agent policy/certification setter.
The startup refusal of managed installations remains in force. The integration
child must reject duplicate/ambiguous configuration policy keys before giving
configuration runtime effect, and establish worker-local authority separately.

## Lifecycle and bounds

`Update` admits one attempt per adapter, with no unbounded work queue. Additional
requests return `busy`; a scheduler may retry later under the current policy.
Different adapters can stage concurrently. Discovery/install/validation share a
finite total deadline with capped attempts and exponential backoff. Defaults:
10 minutes, 3 attempts, 1 second initial / 1 minute maximum backoff, 512 MiB
staging quota and 10 seconds for cleanup. Options enforce hard upper bounds.
Tests use the `testing/synctest` fake clock, including deadlines and retries.

Every policy change cancels and invalidates active work and clears candidate and
retry status. Disable followed by enable cannot restore a generation. Work
already executing may finish only in private staging. Backends must refuse a
canceled context before starting new I/O. Generation and policy are checked
again while holding the lock used for publication and selection acquisition.
A publication committed before disable obtains the lock is retained. Setters
may wait for an already-started bounded trusted-store publication/acquisition;
they do not wait for an installer that ignores cancellation in private staging.
State updates use a separate short lock that never covers storage I/O. Updates
waiting to publish honor their own deadline and can finish cleanup/state changes
while another adapter's longer selection/acquisition operation holds the
publication lock.

Cleanup has a separate deadline after cancellation. Failure quarantines that
adapter: it cannot allocate another stage in this coordinator's lifetime.
Storage must enforce quotas across crashes, count sealed unpublished candidates
as staging, clean up partial failed reservations, and preserve selected slots,
leases and rollback references. Neither context cancellation nor an installer
limit argument alone establishes a disk quota or security boundary.

`Close` cancels and joins work. It stops admission and cancels every update in
flight before it waits for anything, even when the caller's context is already
done; that context bounds only the join. It does not wait for the publication
lock, so a long selection or acquisition cannot delay cancellation. `nil` means
every update has finished. `canceled` means work is canceled but joining is
incomplete; calling `Close` again continues the join. Integration must not start
a replacement updater until joining and storage recovery complete. No backend
goroutine is detached on timeout. Thus a backend that ignores cancellation can
delay completion, but cannot publish a stale generation or admit another
simultaneous update for that adapter. Only a publication that passed its final
check before `Close` may still commit, and the join waits for it.

## Selection, pinning and rollback

An ordinary update changes `Current` only. `Confined`, `LastVerified` and
`LastWorking` stay independent. Installer output can supply only bounded release
metadata and an untrusted digest, never a trusted receipt. Status exposes only
fixed-size identities, typed reasons and bounded attempt/retry state; provider
and store error text is discarded. A missing confined selection refuses.

Acquire pins a selected immutable object under the publication lock. Updates,
disable and shutdown do not release sessions' leases. The fake-store continuity
tests prove coordinator reference retention, not real launch/receipt integrity.
The concrete immutable execution object, receipt validation and cross-process
storage lock must be proved in #1467; real session integration remains #1470.

To pin the ordinary version against automatic changes, disable that adapter's
updates (or the global switch); keep the selected immutable slot and existing
leases. Disable does not roll back a previously committed update. An explicit
ordinary rollback must use the trusted store's separately reviewed operator
selection path to a retained immutable identity, while updates remain disabled.
It must preserve confined/verified selections and running leases. No rollback
setter or artifact deletion is introduced here. An existing external/custom
pinned command remains external and cannot be silently adopted. No automatic
pruning is authorized; retention and recovery implementation belong to #1467.

Adapters implement `Installer`; trusted storage implements `Store`. Their
contracts in `coordinator_interfaces.go` are requirements, not claims that a
directory owned by the same OS principal is tamper-proof. End-to-end confinement,
platform support, certification custody and immutable execution remain explicit
later-child acceptance and independent authority-review gates.
