# Held-file Put back preservation and refusal acceptance procedure

This is the documentation-only preparation for [#2405](https://github.com/yousan/hataori/issues/2405),
cut from [#1287](https://github.com/yousan/hataori/issues/1287). It performs no
restoration or cleanup. All evidence rows start **NOT RUN**. The merged
primitives are unwired: passing their disposable tests does not enable Put back,
prove a live approval, or complete the parent.

## Merged baseline and limits

Paths and existing selectors below were checked against merged main
`718bc362b54d721a07caf6c4935130a14e0797f7`. Recheck them at the tested revision.
No open PR supplies an implementation for this procedure.

| Boundary | Merged source |
| --- | --- |
| Immutable before-content and private-state assumptions | [Snapshot contract](../supervisor-snapshot-storage.md), [snapshot helper](../../internal/supervisor/file_snapshots.go) |
| Bound original/displaced versions, readback and preparation | [put_back_preparation.go](../../internal/supervisor/put_back_preparation.go), [tests](../../internal/supervisor/put_back_preparation_test.go) (#1456) |
| Result fields and serialized caller contract | [put_back_restore.go](../../internal/supervisor/put_back_restore.go) |
| Linux retention, namespace mutation and verification | [put_back_restore_linux.go](../../internal/supervisor/put_back_restore_linux.go), [tests](../../internal/supervisor/put_back_restore_linux_test.go) (#1527) |
| Read-only inventory of verified preparation identities | [put_back_inventory.go](../../internal/supervisor/put_back_inventory.go), [Linux scan](../../internal/supervisor/put_back_inventory_linux.go), [tests](../../internal/supervisor/put_back_inventory_test.go) (#1552) |
| Non-Linux refusal | [restore fallback](../../internal/supervisor/put_back_restore_other.go), [restore test](../../internal/supervisor/put_back_restore_test.go), [inventory fallback](../../internal/supervisor/put_back_inventory_other.go) |
| Future integrated behavior | [Overview section 7.1, Text by others, rule 3](../design/overview.md#71-supervisor-agent), [#1287 integration handoff](https://github.com/yousan/hataori/issues/1287#issuecomment-7402006340) |

Preserve the [#1527 handoff recorded on #1287](https://github.com/yousan/hataori/issues/1287):

- Source parent directories must already exist for restoration. Preparation may
  record absence through a missing parent; that does not authorize creating it.
- Restoring bytes into absence creates a daemon-owned `0600` file. Replacement
  of an existing file preserves its **current** access facts. Snapshots do not
  retain historical mode/ACL, so neither result is historical metadata restoration.
- Retention-link success and rename success are different observations. Keep
  the preceding attempt identity after recovery-required, including when a
  later call returns an empty attempt name. Ordinary retry and re-preparation
  must not bypass extra live links.

Use only daemon-controlled private state and disposable source roots with the
snapshot contract's verified POSIX mode/ACL access assumptions. Permissions
do not isolate hostile code with the daemon's UID. Unsupported filesystem
access models remain unproved; `ENOTSUP` from an ACL lookup is not privacy
evidence. Non-Linux refusal is not successful restoration on macOS.

## Fixture and evidence protocol

For a future execution, give each independent case fresh private `STATE` and
`SOURCE` fixtures, and a private evidence directory outside both. These are
aliases, never production paths. Use the existing package test fixtures for
primitive checks. Additional two-file/integration scenarios below are planned
checks, not commands or tests already shipped. Do not add a live command or
invent an approval payload to fill a missing harness.

The listed tests assert bounded subsets of the checks below; their normal
output does not export full digests, inode/access inventories or attempt
records, and their temporary directories are torn down on exit. Save test
output as bounded baseline evidence only. Full row PASS requires a separately
reviewed disposable harness or in-test observation that captures the required
facts **before** fixture teardown, retaining copies in the private evidence
directory. Until that capture exists, leave the uncovered observations NOT RUN;
do not reconstruct them from a passing test log. Preparing this document adds
no harness or test instrumentation.

1. Record revision, OS, architecture, filesystem/access-model assumptions,
   fixture ownership and exact selector/subcase. Serialize **all** source and
   state writers, including open descriptors and parent namespace changes,
   through the restore caller's synchronous, exactly-once operation boundary.
   Explicit race cases inject only the named fixture change at that boundary.
2. In `SOURCE`, use `notes/held` for file A and reserve `notes/held-b` for the
   two-file case. Include binary original/displaced bytes (NUL, non-UTF-8 and
   CRLF), an existing empty file, and explicit absence as separate variants.
   Put unrelated binary sentinel work at `notes/untracked` and outside the
   source root. Never use real untracked work as a sentinel.
3. Before snapshotting, save each original's existence and SHA-256 of its raw
   bytes. Before preparing Put back, save the current/displaced version the same
   way. Record absence explicitly: it is the empty **version string**, not
   SHA-256 of an empty file. Keep reference/envelope digests separately from
   content digests; preserve scope, relative path and exact before/current
   binding. Save immutable byte copies privately for direct byte comparison.
4. Before and after the operation (and after each injected change), inventory
   source, private snapshot/preparation state, restore attempt history and both
   sentinels. Record relative names, object types, symlink targets without
   following them, device/inode identities, link counts, UID/mode/ACL facts,
   existence and raw-byte digests for regular files. Apart from the named
   injection, preserve every previously recorded object. An injected edit is
   the comparison baseline for refusal; distinguish it from any
   operation-induced change.
5. Save the error, `Status`, `Attempt`, `RetentionLinked` and `Mutated` independently.
   Reopen private roots. For intact, published preparations, verify both
   versions by bound readback. For deliberately corrupt/missing evidence,
   require verification to reject it and preserve the post-injection baseline
   plus the independent original/displaced byte copies. Where no usable
   preparation exists (including unsupported platforms), require refusal and
   no usable reference, rather than successful readback.
   Compare raw bytes as well as digests; verify the actual displaced inode's
   retained name where applicable. New attempt evidence may be added, but no
   existing evidence, unrelated work or sentinel may disappear or be overwritten.
   When a race changes a displaced inode, retain both its prepared bytes and
   the later inode bytes; equality with the old digest is no longer expected.
6. Record PASS only when every row-specific condition and preservation check
   holds. Missing observation or skipped subcases stay NOT RUN with a hold;
   unexpected loss or false success is FAIL. Retain private raw evidence and
   publish sanitized aliases/digests only, with no file bodies, credentials,
   machine paths or account identifiers. Preparing this document grants no
   deletion, adoption, pruning, automatic reconciliation or live approval.

The existing tests own temporary fixtures and their own child processes. Their
normal fixture teardown is not authority to delete recovery history elsewhere.
This procedure supplies no cleanup command; preserve any separately retained
fixture evidence pending its owner's independently authorized disposition.

## Result interpretation and recovery hold

| Observed result | Binary interpretation |
| --- | --- |
| `restored`, no error | Require exact original bytes or original absence, verified bound preparation, retained displaced version/inode where present, and unchanged unrelated work. Both-absent is a verified no-op and need not create an attempt. |
| `refused` | No success claim. Early binding/ownership/path refusal must leave source and prior state unchanged; a later refusal can leave new staging evidence. Preserve and inspect it. |
| `recovery-required` | A retention link may have been created, or extra live links were observed. Preserve the preceding attempt and all evidence; block ordinary Put back retry/re-preparation as a recovery path. |
| `uncertain` | Rename was attempted, but outcome or durability was not certified. Preserve both versions, unknown inodes and all attempts; do not guess, roll back or retry automatically. |

`RetentionLinked=true` means this call observed successful retention-link
creation. It does not mean rename ran. `Mutated=true` means a successful rename
syscall was observed; it does not certify final verification or durability.
Either flag being false does **not** prove non-execution: the link/rename can
complete before its error response. A crash can leave no returned result at all.

For recovery-required, keep a durable association with the **preceding** attempt,
preparation, scope/path and original/current binding in the evidence record.
Do not replace it with an empty `Attempt` from a refused retry. The current
preparation helper can reuse a valid reference while extra live links remain;
that is not clearance to restore. The existing retry regression demonstrates
that restoration still returns recovery-required even after re-preparation.
The integrated caller must retain the identity and stop offering ordinary
retry, pending separately authorized operator reconciliation. This procedure
authorizes no link removal or link adoption, even for apparently known links.

Inventory `complete` means a bounded, verified observation of preparation
identities in the snapshot directory, with no file bodies or other-scope
identities returned. It neither scans restore-attempt history nor certifies
live ownership, approval or absence of recovery work. Inventory `incomplete`
or `refused` is never an empty successful inventory. Preserve scratch and
unrecognized evidence; discovery grants no repair or pruning authority.

## Merged primitive checks

Every row also applies the fixture/evidence protocol above. These are binary
oracles to use when execution is authorized; none is an execution claim here.
Selectors in a row all reside in its linked test file(s).

| ID / disposable variation | Existing selectors | Required outcome |
| --- | --- | --- |
| P1: original bytes, original absence, current absence, existing empty file; reopen and repeated preparation | Preparation: `TestPutBackPreparationRetainsExactVersions`, `TestPutBackPreparationEmptyAndOriginalAgain`, `TestPutBackPreparationBoundReadback`; restore: `TestPutBackRestoreBytesAbsenceAndEmpty` | Preparation changes no source bytes. Readback retains exact original and displaced bytes/absence. Successful restore yields original bytes/absence; the displaced snapshot and actual displaced inode remain where present. Empty and absent stay distinct; sentinels remain. |
| P2: wrong scope/path/version/reference, stale content, unknown ownership, symlink and extra hard-link | Preparation: `TestPutBackPreparationRefusals`, `TestPutBackPreparationSourceOwnershipRefusal`; restore: `TestPutBackRestoreRequiresExactBindingAndBoundary` | Wrong/stale/unknown/symlink cases refuse without overwriting new work or prior evidence. Extra live hard-links require recovery. Compare against the inventory after injection, including the symlink target and outside sentinel. |
| P3: changes at mutation boundary | `TestPutBackRestoreMutationBoundaryChangesRefuse` | For bytes, leaf/parent identity, namespace entry, mode/ACL, ownership, manifest, attempt/snapshot/staged changes, no rename is accepted. Expect recovery-required with observed retention, not restored; preserve injected work and retained inodes. ACL skips remain unproved. |
| P4: retention completed, then refusal/sync failure; ambiguous link error | `TestPutBackRestoreRetainedRefusalRequiresRecoveryOnRetry`, `TestPutBackRestoreAmbiguousRetentionErrorRequiresRecovery` | First result is recovery-required, with nonempty attempt. Observed-link case has `RetentionLinked=true`, `Mutated=false`; ambiguous-link case may have the retained inode with both flags false. Existing regression retries (including after re-preparation) still require recovery, create no new attempt, and leave history unchanged. These injected test calls are not instructions to retry live. |
| P5: descriptor writes, final-name replacement, newly created absent target, ambiguous rename error | `TestPutBackRestoreOpenDescriptorWritesRemainRecoverable`, `TestPutBackRestoreFinalNameRaceRetainsUnknownInode`, `TestPutBackRestoreAbsentTargetNeverOverwritesNewWork`, `TestPutBackRestoreAmbiguousRenameErrorRetainsEvidence` | Return uncertain rather than certify success. Keep late descriptor work, the unknown exchanged inode and prepared displaced bytes; an absent-target race must not overwrite newly created work. Error/false mutation flag alone proves no safe retry. |
| P6: unsupported exchange/cross-device retention/sync failures; current ACL and serialized contenders | `TestPutBackRestoreUnsupportedExchangeAndSyncRefuse`, `TestPutBackRestorePreservesACLAndSerializes` | Unsupported guarantees never return restored or use a destructive fallback. Preserve all prior evidence. For supported existing-file replacement, current access stays equal and only one serialized contender restores. Do not infer historical ACL restoration or permission isolation. |
| P7: preparation/restore process interruption | `TestPutBackPreparationCrash`, `TestPutBackRestoreCrashBoundaries` | Use the boundary matrix below; no partial publication is usable, both prepared versions and sentinels survive, and any displaced live inode remains recoverable. These are process exits, not power-loss proof. |
| P8: read-only inventory; corrupt/missing/linked evidence; interrupted publication; scan limits and swaps | `TestPutBackInventoryVerifiedScopeAndNoBodies`, `TestPutBackInventoryCorruptMissingAndLinkedEvidence`, `TestPutBackInventoryInterruptedPublication`, `TestPutBackInventoryFiniteLimitsAndPrivateRoot`, `TestPutBackInventoryNamespaceAndObjectSwaps`, `TestPutBackInventoryMissingAndUnsupportedState` | No source/state changes; only verified requested-scope identities, no bodies. Corruption, unknown/orphan scratch, limit exhaustion and namespace changes cannot become empty success. Verified complete publication may be inventoried after interruption; scratch alone is not a preparation. |
| P9: unsupported platform | `TestPutBackPreparationUnsupportedPrivacyPlatform`, `TestPutBackRestoreUnsupportedPlatform`, `TestPutBackInventoryMissingAndUnsupportedState` | On non-Linux, refuse before restoration; no usable preparation, rename or attempt. This does not prove a supported non-Linux restore. |

### Supplemental primitive observations

These are required explicit oracles, not additional shipped selectors. P1's
existing tests check bytes/absence but do not assert the restored-into-absence
owner/mode or exercise missing parents. Use the capture boundary above and
leave these observations NOT RUN until independently captured:

- **S1, access into absence:** with existing source parents and a fixture umask
  permitting owner read/write, restore original bytes into current absence.
  Require byte equality, owner equal to daemon effective UID and mode `0600`;
  do not claim historical ACL/mode restoration. Parent identities/access and
  unrelated sentinel work stay unchanged; original and displaced-absence
  evidence remain readable. In the existing-file variant, compare current
  access before/after instead of historical metadata.
- **S2, missing source parent:** prepare explicit original/current absence for
  `notes/missing/held`, leaving `notes/missing` absent. Attempt restoration
  only in the disposable harness. Require refusal, no creation of that parent
  or leaf, no rename, and unchanged existing parent identities/access,
  preparation state, absence facts and sentinels. Preparation's ability to
  record missing-parent absence is not restoration permission to create it.

### Crash boundary observations

The preparation test uses `putBackBoundaries` and the `displaced-`-prefixed
`snapshotBoundaries` from [snapshot tests](../../internal/supervisor/file_snapshots_test.go).
Save the exact expanded boundary list from the tested source. At
`current-checked`, `directory-synced`, `displaced-prepared`, `temp-created`,
`temp-partial`, `temp-written`, `temp-synced`, `published`,
`publication-synced` and `verified`, retain all originals and displaced bytes.
Before record publication there is no usable record; after publication verify
the whole record and both snapshots. Never promote scratch. Reopen/re-prepare
in this preparation-only test does not authorize retrying a retained restore.

The restore parent test drives its own `TestPutBackRestoreCrashProcess` child;
do not invoke that child alone or set its fixture environment manually.

| Restore interruption | Evidence oracle |
| --- | --- |
| `validated`, `attempt-created`, `manifest-synced`, `original-synced` | Public current bytes and prior preparation remain; preserve any new partial attempt/staging evidence. Do not infer an attempt exists at `validated`. |
| `displaced-linked`, `displaced-retained`, `before-mutation` | Public current inode remains, with retained link and preparation evidence. Treat extra live links as a recovery hold; no ordinary retry/re-preparation bypass. |
| `mutated`, `namespace-synced`, `verified` | Public original bytes and private displaced inode remain with prior preparation. No returned result is available to certify completion; keep the attempt and recovery hold until separately reconciled. |

The shipped restore crash test covers an existing original and displaced file.
Its byte-level survival checks do not prove every absence variant, power-loss
durability, a caller's durable attempt association or persistent conversation
marks. Those remain future integration evidence, not additional tests claimed
by this document. Do not edit the separate crash-helper work of #2324 here.

### Selector verification without executing restoration

From the repository root, list compiled tests without running their bodies:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -list '^TestPutBack(Preparation|Restore|Inventory)'
```

Match **every** selector above to an exact declaration in its linked file and
to the list for its target OS. Linux-specific tests are absent from non-Linux
builds; common platform tests may skip on Linux. A zero-test or skipped run
does not satisfy a case. Check every relative link resolves at the recorded
revision. Listing is only selector validation, never a PASS for P1-P9.

For a future authorized disposable primitive run, select only its relevant
existing tests, for example:

```sh
GOMAXPROCS=4 go test -count=1 -timeout 5m ./internal/supervisor \
  -run '^TestPutBack(RestoreBytesAbsenceAndEmpty|RestoreRetainedRefusalRequiresRecoveryOnRetry|RestoreAmbiguousRetentionErrorRequiresRecovery)$' -v
```

Record command, selected subcases, skips, duration and raw output. Keep tmux
tests CI-only and follow the repository's [merge gate](../testing.md#the-merge-gate);
these examples replace none of its required checks or reviews.

## Future integration checks: held pending #1284/#1285/#1286

No shipped selector above proves the following live approval/provenance or
two-file behavior. Do not enable restoration, add a UI/API approval, or choose
the unresolved ten-file accounting / act-mode rule to execute them. Wait for
[#1284](https://github.com/yousan/hataori/issues/1284)'s policy resolution,
[#1285](https://github.com/yousan/hataori/issues/1285)'s held-write and restart
integration, and [#1286](https://github.com/yousan/hataori/issues/1286)'s
content-bound decisions, plus the parent's authorized isolated harness.

| ID / future disposable scenario | Binary acceptance and evidence |
| --- | --- |
| F1: scoped current approval; stale/replayed/cross-scope/wrong-person decision | Only the exact current scoped decision restores once. Every other decision leaves current bytes/absence, both prepared versions, sentinel work and all evidence intact. Record verified principal/scope/path/content/decision identity and event positions privately. Fake filesystem tests cannot certify this. |
| F2: two files A/B held at once, independent originals/displaced versions | Record separate bindings/digests and attempts. Restore A only: A has exact original bytes/absence and retained displaced work; B's current bytes, hold and both versions remain. Then stale B must refuse, preserving A's history and both sentinels. A fresh independently authorized B decision may restore only B. Observe scope holding while either remains; follow the resolved policy, not an inference from a helper. No current two-file selector is claimed. |
| F3: readers and reminders across A/B decisions and restart/crash | Have separate disposable conversations/turns read A and B while held, including a reminder created from such a turn. Record persistent provenance before/after each decision and restart: affected conversations, turns and reminders stay marked even when old bytes reappear. Unrelated work stays unchanged. Completion of A must not erase B's hold or any permanent mark. |
| F4: retained refusal/uncertainty recovered by the integrated caller | Interrupt at each applicable boundary, reopen, and observe the same preceding attempt association with intact versions/unknown inodes/sentinels. Extra live links prevent ordinary retry and re-preparation from reopening Put back. No automatic deletion, adoption or reconciliation. Record the separate operator-authorization hold rather than perform reconciliation here. |

Independent implementation, authority/privacy/data-loss and applicable provider
reviews, protocol-version/golden checks and final-head/actual-main gates remain
with the parent. Do not substitute this document or primitive success for them.
This child alone cannot close #1287 or change #1284 policy text.

## Initial evidence record

Tested revision / OS / filesystem: ______. Private fixture and evidence aliases:
______. Command and selector audit reference: ______. Reviewer/date: ______.
Record per-subcase before/after digest, existence, inode/link-count and access
inventories separately; the table is an index, not a replacement for them.

| Case | Before/after inventory and byte/digest comparison | Result / attempt / retention-link / rename observations | Evidence / hold | Verdict |
| --- | --- | --- | --- | --- |
| P1 bytes / absence / empty / reopen | | | | NOT RUN |
| P2 binding / stale / ownership / links | | | | NOT RUN |
| P3 mutation-boundary changes | | | | NOT RUN |
| P4 retained refusal / retry guard / ambiguous link | | | | NOT RUN |
| P5 descriptor / final-name / absent-target / ambiguous rename | | | | NOT RUN |
| P6 platform guarantees / access / serialization | | | | NOT RUN |
| P7 each preparation and restore crash boundary | | | | NOT RUN |
| P8 inventory / publication / limits / swaps | | | | NOT RUN |
| P9 non-Linux refusal | | | | NOT RUN |
| S1 restored-into-absence owner/mode and parent preservation | | | Supplemental capture absent | NOT RUN |
| S2 missing-parent refusal without creation | | | Supplemental capture absent | NOT RUN |
| F1 current scoped approval | | | #1284/#1285/#1286 and isolated harness | NOT RUN |
| F2 two-file retention | | | Integrated hold/decision path absent | NOT RUN |
| F3 permanent marks / reminders / restart | | | Integrated provenance evidence absent | NOT RUN |
| F4 caller recovery identity and blocked retry | | | Integrated recovery handoff absent | NOT RUN |

Overall primitive evidence: **NOT RUN**. Overall live/integration evidence:
**NOT RUN**. Outstanding authorization, review and parent holds: ______.
