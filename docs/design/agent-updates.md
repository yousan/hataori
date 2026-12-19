# Managed agent CLI updates

Tracking: #1463. The first child (#1465) implements configuration parsing and
the pure eligibility policy. It performs no downloads, installs, promotions or
managed launches. A managed installation request currently refuses at startup;
it must never fall back to an external command. The remaining contracts below
are requirements for later children, not claims of implemented protection.

## Operator policy

The instance configuration is read at daemon startup. `agent_updates.enabled`
defaults to true; `agent_updates.check_interval` defaults to `24h`, bounded to
`1h` through `168h`. Each adapter's `installation` defaults to `external`, and
its `auto_update` defaults to true. Automatic work requires all three: global
enable, explicit `managed` installation, and adapter enable. Unknown modes and
invalid types/cadences refuse. An explicit `command`, including an empty one,
cannot be combined with managed installation.

This leaves every existing PATH, custom wrapper and pinned installation under
operator control. A global enable alone cannot adopt it. Disabling automatic
updates retains installation mode and the selected version. External vendor
updaters are outside this switch; hataori does not modify their configuration.
No chat, agent, plugin or dashboard setter is added. Existing operator config
authority remains the only source of this policy.

## Coordinator and adapter handoff (#1466)

Core owns scheduling, policy generations, cancellation, status, retention and
selection. Adapter code owns release discovery and the supported source,
artifact format and platform matrix. The installer interface must take a
context and private staging destination and return a bounded artifact identity;
it must not return trusted confinement certification or write selection state.
The exact interface is frozen in #1466 before installer work starts.

An attempt has a finite timeout and capped exponential retry backoff. It checks
policy before discovery, before download/install and under the promotion lock.
Disable invalidates queued/staged attempts and cancels in-flight operations.
Already started I/O may complete only into unselected private staging; it can
never publish after disable. A stage that ignores cancellation still cannot
promote with an obsolete generation. Shutdown cancels and joins automatic work
before a replacement daemon starts with newly read configuration. Until that
restart, editing the file alone does not change a running daemon's policy.

Promotion already committed before disable is retained. Disable neither rolls
back selections nor stops running turns. Restart recovery must revalidate
policy and identity instead of promoting an old queued intent. Discovery,
verification, installation or promotion failure leaves previous selections
available. Status uses bounded typed reasons, not raw installer output, URLs,
authentication or arbitrary errors. It distinguishes current ordinary,
candidate, last working, last verified, retry time and blocked reason.

## Immutable slots and confined selection (#1467)

The managed store retains complete immutable artifact slots. Staging and atomic
selection publication are serialized across processes. Ordinary and confined
selection pointers are independent. An ordinary selection may advance to a
source-verified candidate while confined selection stays on its last certified
artifact. With none, confined launch refuses. No automatic pruning is included;
running hosts, pending launches, resume requirements and rollback references
keep old artifacts reachable.

A confinement receipt must bind artifact contents (including executable and
runtime dependencies), version, OS/architecture and the exact confinement
contract/catalog identity. It comes from an independently trusted verification
authority, not from an installer, CLI version output, workspace file or requester.
Trust-anchor custody, revocation and receipt validation must be independently
reviewed. A receipt found alongside an artifact is not automatically trusted.

Validate before executing any artifact code, including probes and `--version`.
The actual execution must use the same validated object and dependencies,
without a hash-then-path-exec replacement window. A private directory writable
by the same untrusted OS principal, chmod alone, or a resolved symlink alone
cannot establish this boundary. #1467 must prove the concrete platform-specific
execution and storage boundary, or refuse the unsupported path. No fallback to
a mutable PATH command is permitted. Vendor self-updaters must be unable to
mutate a verified slot; environment flags alone are not the integrity boundary.

The existing version admission checks remain in place until a bounded adapter
handoff integrates the stronger path. Current release certification remains
#1444's responsibility. This design neither certifies a version nor widens any
allowlist. Existing authentication and worker-upgrade contracts remain separate.

## Integration and proof (#1468–#1470)

Adapter installers are limited to explicitly supported official artifacts and
platforms; arbitrary operator install methods are never silently upgraded.
Remote workers need their own local operator authority and compatible managed
store; a reconnect cannot install anything. Existing session hosts and active
turns keep their executable and confinement contract for their lifetime.
Resume compatibility must be decided explicitly before changing a sleeping
session's artifact. Failed starts must not erase the last working selection.

Regression proof must cover global/per-adapter disable, queued and in-flight
cancellation, failed update retention, simultaneous launch/update, uncertified
candidate refusal, forged or mismatched receipts, replacement attempts and
existing-session continuity. Release-response parsers use real captures. All
filesystem/install tests use disposable fixtures. A regression must fail when
its protection is removed.

Each child requires independent other-vendor final-head review and a separate
authority-focused review, full applicable ready-head CI and actual merge-main
CI. Configuration is an executable contract, not a docs-only exception. Real
agent and integration holds stay explicit. Merging this work does not authorize
production settings, deployment, login, release publication or host changes.
