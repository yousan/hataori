# Acceptance procedure: desktop updater verification and tamper cases

Preparation for [#1297](https://github.com/yousan/hataori/issues/1297)
(desktop updates: publish verified updater packages and reject tampering),
under [#1074](https://github.com/yousan/hataori/issues/1074) and
[design §7.4 G–H](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl).
This is a procedure, a case table and a blank record, not an execution
receipt. No updater, feed, package, signature, platform or device was
exercised to write it. It establishes no update support claim and releases
none of the parent's gates.

Nothing here introduces a feed URL, a publication, a signing credential, a
new manifest format or an executable updater interface. Where the parent's
requirement needs something the repository does not have yet, this document
names the missing seam instead of inventing a command. The recorded holds
stay as they are: [#1530](https://github.com/yousan/hataori/issues/1530)'s
completion validation and [#1296](https://github.com/yousan/hataori/issues/1296)'s
signing/distribution gate. #1297 keeps its implementation, execution,
platform evidence, decisions and acceptance; independent reviews, final-head
CI, the merge gate and actual-main verification still apply.

## Source baseline

All paths, functions, refusal reasons and test names below were checked
against merged `main` at `ee528cd431748d0aec88b560513e8c06f9f4eec9` (the
baseline). Before execution, record the actual source revision and reconcile
any difference with these sources.

| Contract | Source at the baseline |
| --- | --- |
| Update procedure, manual-first policy, signing caveat | [Design §7.4 G](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl) |
| Installers, draft-only delivery, feed/metadata needs | [Design §7.4 H](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl) |
| Strict manifest decoding (JavaScript, `platform` `darwin` only) | [`update-manifest.mjs`](../../desktop/src/update-manifest.mjs) (`decodeUpdateManifest`), [tests](../../desktop/test/update-manifest.test.mjs) |
| Strict manifest decoding (Go, `darwin` or `linux`) | [`decode.go`](../../internal/desktopmanifest/decode.go) (`Decode`), [tests](../../internal/desktopmanifest/decode_test.go) |
| Payload length and digest | [`update-payload.mjs`](../../desktop/src/update-payload.mjs) (`verifyUpdatePayload`), [tests](../../desktop/test/update-payload.test.mjs) |
| Release identity and compatibility decision | [`update-compatibility.mjs`](../../desktop/src/update-compatibility.mjs) (`updateReleaseIdentity`, `decideUpdateCompatibility`), [tests](../../desktop/test/update-compatibility.test.mjs) |
| Candidate-bound observation of current/host facts | [`update-observation.mjs`](../../desktop/src/update-observation.mjs) (`collectUpdateObservation`), [tests](../../desktop/test/update-observation.test.mjs) |
| Status projection | [`update-status.mjs`](../../desktop/src/update-status.mjs) (`projectUpdateStatus`), [tests](../../desktop/test/update-status.test.mjs) |
| Launch-time check of the bundled manifest (not an update helper) | [`manifest.mjs`](../../desktop/src/manifest.mjs) (`verifyManifest`) |
| Packaging and manifest writing (macOS only) | [`package.mjs`](../../desktop/scripts/package.mjs) |
| Hosted checks and draft-only delivery | [Desktop workflow](../../.github/workflows/desktop.yml), [`draft-release.mjs`](../../desktop/scripts/draft-release.mjs) |
| Delivery checks | [Testing](../testing.md#the-merge-gate) |

At the baseline none of the five update helpers, nor `internal/desktopmanifest`,
is imported by the app, the launcher, the packaging scripts or the daemon.
They are pure, unwired helpers. A passing helper test is evidence about that
helper's decision only.

## Three kinds of evidence

Keep three layers apart in every run and every record. Passing one layer
never stands in for another.

1. **Helper decision.** A merged helper, given supplied bytes or normalized
   facts, refuses or reports eligibility as the case table expects. This is
   repository evidence. It needs no platform, account or network, and it
   says nothing about where the bytes or facts came from.
2. **Authorized download and install.** An updater, under the parent's
   authorization, fetches one candidate, verifies it with the layer-1
   decisions, installs the daemon into a new `<root>/bin/<version>/`,
   switches the launcher under the update lock and restarts only the
   daemon, as design §7.4 G describes. Missing at the baseline:
   - no invocation seam fetches a candidate or supplies a payload reader;
   - no source of authenticated expected digests exists: the payload
     receipt proves byte equality to a caller-supplied digest, and the
     manifest decoders establish no signature or provenance;
   - no staging into `<root>/bin/<version>/`, no update lock, and no
     launcher switch exist for updates;
   - no authoritative collector supplies `readCurrent`, `readHosts`,
     `probeDatabase` or `probeHost` to `collectUpdateObservation`;
   - no producer supplies the observation that `projectUpdateStatus`
     projects, and no window shows it.
   Every layer-2 row stays `NOT RUN` until the parent's implementation
   provides these seams and the run records their exact revision.
3. **Published updater-feed evidence.** The platform's own updater receives
   each platform's archive, package and metadata tied to one signed
   app/daemon release (#1297's first criterion), and the explicit
   check/download state rejects a wrong version or tampered content. How a
   feed or its metadata is itself authenticated is not decided by the design
   at the baseline; it stays with #1297's implementation and #1296's
   decisions, and this document adds no requirement for it. Design §7.4 G
   reads macOS auto-update as requiring a signed app **(unverified)**, and
   §7.4 H holds public releases and feeds behind the signing/distribution
   gate (#1296). This layer is listed so it is not forgotten; nothing in it
   is authorized by this preparation.

Record the platforms separately:

| Platform evidence | Layer 2 needs | Layer 3 needs | Present at the baseline |
| --- | --- | --- | --- |
| macOS arm64 and x64 | Candidate DMG/app with `desktop-manifest.json`; payload bytes for both executables; install into `<root>/bin/<version>/` | The updater's archive and feed for each architecture, tied to the signed release under #1296's decision | `.dmg` packaging and the format-1 manifest (`platform` `darwin`), delivered only to an unpublished draft release; no update archive, no feed |
| Windows (x64, Linux daemon in WSL) | Installer `.exe` with the bundled Linux daemon and manifest; keeper kept alive across replacement (§7.4 G) | The maker's update packages and metadata, tied to the signed release under #1296's decision | Nothing: no Windows package, no update metadata. `Decode` accepts `platform` `linux`, but `decodeUpdateManifest` and `verifyManifest` accept only `darwin` |

The Windows rows therefore stay `NOT RUN` at every layer until packaging
exists. A Linux manifest accepted by `Decode` is not Windows package evidence.

## Case table

Layer-1 expectations. "Refusal" quotes the helper's fixed reason or error
message as it reads at the baseline. Each row names the existing test that
already asserts it. The fixtures in these tests are application-owned
manifests and normalized facts, not captured release artifacts; that is all
layer 1 can claim.

Short names: **MJ** `update-manifest.test.mjs`, **MG** `desktopmanifest`
`decode_test.go`, **PL** `update-payload.test.mjs`, **PE**
`update-payload-empty-chunk.test.mjs`, **CP**
`update-compatibility.test.mjs`, **OB** `update-observation.test.mjs`,
**ST** `update-status.test.mjs`. CP cases are the named entries of its
`cases` table; OB change cases run as `refuses <name> change during a host
probe`, and OB bad cases as `no eligible observation for <name>`. The OB bad cases
assert only that the result is not eligible and has no observation, not
its reason: where a row cites one (T7 `unverified candidate`, S13
`unknown generation`, S14), the quoted reason is the implementation's, and
the test does not check it.

### Matching release

| ID | Input | Expected | Helper | Test reference |
| --- | --- | --- | --- | --- |
| R1 | Valid format-1 manifest, both architectures, optional `-dev.<40 hex>` suffix | Decoded with every identity byte kept; the JavaScript record is frozen, Go's `Manifest` is an ordinary value | `decodeUpdateManifest`, `Decode` | MJ `preserves exact format-1 identities for both supported architectures`, `accepts only a 40-digit lowercase hex dev suffix on a version`; MG `TestDesignedPlatforms` |
| R2 | Exact payload bytes read in bounded chunks | Receipt `{sourceIdentity, sha256, byteLength, maxBytes}` | `verifyUpdatePayload` | PL `complete exact bytes verify with bounded partial reads and a source-bound receipt` |
| R3 | Verified candidate, matching versions/platform/protocol, fresh database and host proofs, mixed host releases | `{eligible: true, reason: 'compatible'}`, advice only | `decideUpdateCompatibility` | CP `matching verified candidate and mixed compatible live hosts are eligible advice only` |
| R4 | Stable reads of candidate, selection, database, all hosts including detached ones | Eligible with a frozen observation; no candidate executed | `collectUpdateObservation` | OB `collects exact candidate, database and every host including detached hosts without executing a candidate`, `equivalent object keys, host enumeration and capability ordering remain eligible` |
| R5 | Observations bound to instance/attempt/revision/phase, each proof for the target | `complete` / `running_verified` only after every proof | `projectUpdateStatus` | ST `every accepted phase has distinct pending and confirmed observations`, `stage and selection require explicit candidate-bound prerequisite observations` |

### Wrong app or daemon version

| ID | Input | Expected refusal | Helper | Test reference |
| --- | --- | --- | --- | --- |
| V1 | Candidate app or daemon version unknown, or running app/daemon version unknown | `version_unknown` | `decideUpdateCompatibility` | CP `unknown candidate app`, `unknown candidate daemon`, `unknown running app`, `unknown running daemon` |
| V2 | Candidate app or daemon version differs from the manifest version | `version_mismatch` | `decideUpdateCompatibility` | CP `candidate app mismatch`, `candidate daemon mismatch` |
| V3 | Running app and running daemon differ | `version_mismatch` | `decideUpdateCompatibility` | CP `running app daemon mismatch` |
| V4 | Older release offered as rollback with proofs for the newer one | `verification_mismatch`, then `database_identity_mismatch`, then `host_compatibility_mismatch` until each proof is fresh | `decideUpdateCompatibility` | CP `rollback needs fresh explicit database and every host compatibility fact` |
| V5 | Malformed version string: a `v` prefix, a trailing newline, a dev suffix that is not 40 lowercase hex, other suffixes | Throws `Invalid desktop update manifest` / Go `desktopmanifest: invalid format-1 manifest` | `decodeUpdateManifest`, `Decode` | MJ `refuses unknown, missing and invalid fields without coercion`, `accepts only a 40-digit lowercase hex dev suffix on a version`; MG `TestRefusesAmbiguityAndMalformedFields` (`v1.2.3`); the shared parity corpus, read by `desktopmanifest` `TestParityCorpus` and `update-manifest-parity.test.mjs`, refuses a `v` prefix, dev suffixes of 39 and 41 digits and of uppercase hex, `-beta`, `+build` and a trailing newline in both decoders |
| V6 | Current version equals target version without proofs | `unknown` (no completion) | `projectUpdateStatus` | ST `matching current and target version alone cannot show completion`, `stale mismatched or missing candidate and version facts cannot invent progress` |
| V7 | Candidate app version changes while hosts are probed | `candidate_changed` | `collectUpdateObservation` | OB `candidate app` change |

### Tampered manifest or payload

| ID | Input | Expected refusal | Helper | Test reference |
| --- | --- | --- | --- | --- |
| T1 | Duplicate keys, including escaped and nested digest members | Throws `Invalid desktop update manifest` / Go refusal | `decodeUpdateManifest`, `Decode` | MJ `rejects duplicate keys including escaped and nested digest members`; MG `TestRefusesAmbiguityAndMalformedFields` |
| T2 | Unknown, missing, case-variant or wrongly typed fields | Throws, no coercion | `decodeUpdateManifest`, `Decode` | MJ `refuses unknown, missing and invalid fields without coercion`, `checks numeric tokens before conversion can round invalid identities`; MG `TestRefusesAmbiguityAndMalformedFields` |
| T3 | Invalid UTF-8, truncated or trailing data, non-byte input; Go: a failing or nil reader | Throws | `decodeUpdateManifest`, `Decode` | MJ `enforces UTF-8, complete JSON, and inclusive byte bound`; MG `TestRefusesAmbiguityAndMalformedFields` (truncated and trailing data), `TestReaderFailure` (reader failure, nil reader). No Go test has invalid UTF-8 |
| T4 | Manifest commit changed after verification | `verification_mismatch` | `decideUpdateCompatibility` | CP `changed commit` |
| T5 | Executable digest changed, same version; also with fresh proofs for the changed manifest | `verification_mismatch` | `decideUpdateCompatibility` | CP `same version different executable`, `stale verification with fresh compatibility proofs` |
| T6 | Missing verification, or malformed `files` (one key naming both executables) | `verification_unknown`, `release_unknown` | `decideUpdateCompatibility`, `updateReleaseIdentity` | CP `missing verification`, `malformed manifest`, `files key containing both executable names`; `release identity needs exactly the two executable digests as own keys` |
| T7 | Candidate unverified when observed; digest or verification changed while hosts are probed | `verification_unknown`; `candidate_changed` | `collectUpdateObservation` | OB `unverified candidate`; `candidate digest`, `candidate verification` changes |
| T8 | Payload bytes changed at the same length | Rejects `Payload checksum mismatch` | `verifyUpdatePayload` | PL `empty, truncated, changed and growing streams never succeed` |
| T9 | Read chunks that lie about their size, change on a second access, or have shared backing | Lying size: the actual bytes are counted, so a short payload rejects `Payload length mismatch`. Changing value: read once, so the receipt is for the bytes hashed (success when those match). Shared backing: rejects `Shared payload bytes refused` | `verifyUpdatePayload` | PL `uses actual typed-array bytes rather than overridable size properties`, `reads each result value once, keeping hashed bytes and counted bytes identical`, `shared backing cannot change the measured view during hashing` |

### Length or digest mismatch

| ID | Input | Expected refusal | Helper | Test reference |
| --- | --- | --- | --- | --- |
| L1 | Empty, truncated or growing stream; `maxBytes` below the declared length | Rejects (`Payload length mismatch` or `Invalid payload expectations`) | `verifyUpdatePayload` | PL `empty, truncated, changed and growing streams never succeed` |
| L2 | Bytes on the end-of-stream read | Rejects `Invalid payload EOF` | `verifyUpdatePayload` | PL `bytes on the end-of-stream read after a complete payload are refused` |
| L3 | Matching digest, shorter stream than declared | Rejects `Payload length mismatch` | `verifyUpdatePayload` | PL `matching digest cannot excuse a shorter stream than the declared length` |
| L4 | Reader chunk larger than requested; invalid or stalled results | Rejects after one read | `verifyUpdatePayload` | PL `reader chunks larger than the requested bound are refused after one read`, `invalid, stalled and oversized reader results stop consumption` |
| L5 | Malformed expectations (digest, length, bound, signal); an expectations accessor that throws | Malformed values reject `Invalid payload expectations`; a throwing accessor's own error propagates. Either way nothing is read and the reader is released | `verifyUpdatePayload` | PL `malformed expectations are refused before consumption and reader is released`; `expectation access failure still releases the transferred reader` |
| L6 | Cancellation or deadline before, during, after reads; source or close failure | Rejects; never a receipt | `verifyUpdatePayload` | PL `cancellation before, during and after reads cannot yield success`, `pending reads honor supplied deadline cancellation and are released`, `immediate finite reads yield to scheduled cancellation before completion`, `source or close failures never produce a receipt` |
| L7 | Manifest over 16384 bytes, or a view over shared backing (an unshared resizable buffer is accepted) | Throws `Invalid manifest byte length` / Go refusal | `decodeUpdateManifest`, `Decode` | MJ `enforces UTF-8, complete JSON, and inclusive byte bound`, `bounds actual bytes and refuses backing that can grow concurrently`; MG `TestByteBound` |

### Unknown or incompatible schema and host facts

| ID | Input | Expected refusal | Helper | Test reference |
| --- | --- | --- | --- | --- |
| S1 | Format other than 1, schema below 1 or not a safe integer, unknown `host_capability` | Throws / Go refusal | `decodeUpdateManifest`, `Decode` | MJ `refuses unknown, missing and invalid fields without coercion`; MG `TestRefusesAmbiguityAndMalformedFields` |
| S2 | Platform or architecture unknown / different from the running instance | `platform_unknown` / `platform_mismatch` | `decideUpdateCompatibility` | CP `platform unknown`, `architecture unknown`, `platform mismatch`, `architecture mismatch` |
| S3 | Running control protocol unknown / different | `protocol_unknown` / `protocol_mismatch` | `decideUpdateCompatibility` | CP `protocol unknown`, `protocol mismatch` |
| S4 | Database compatibility unknown | `database_unknown` | `decideUpdateCompatibility` | CP `database unknown`, `database compatibility unknown` |
| S5 | Database proof for another release, or schema migrated since the proof | `database_identity_mismatch` | `decideUpdateCompatibility` | CP `database proof for other release`, `database migrated since proof` |
| S6 | Database proof says incompatible | `database_incompatible` | `decideUpdateCompatibility` | CP `migrated schema incompatible` |
| S7 | Host inventory incomplete or missing | `hosts_unknown` | `decideUpdateCompatibility` | CP `incomplete host inventory`, `host inventory missing` |
| S8 | Host run/release unknown, duplicate host run | `host_identity_unknown` | `decideUpdateCompatibility` | CP `host run unknown`, `host release unknown`, `duplicate host run` |
| S9 | Host protocol unknown / different | `host_protocol_unknown` / `host_protocol_mismatch` | `decideUpdateCompatibility` | CP `host protocol unknown`, `mixed host protocol mismatch` |
| S10 | Host capabilities unknown / missing the manifest's capability | `host_capability_unknown` / `host_capability_mismatch` | `decideUpdateCompatibility` | CP `host capability unknown`, `host capability mismatch` |
| S11 | Host proof missing, for another candidate, or the host replaced since the proof | `host_compatibility_unknown` / `host_compatibility_mismatch` | `decideUpdateCompatibility` | CP `host compatibility unknown`, `host proof for other candidate`, `host replaced since proof`, `host executable changed` |
| S12 | Host proof says incompatible | `host_incompatible` | `decideUpdateCompatibility` | CP `mixed host incompatible` |
| S13 | Generation unknown or changed; selection or database changed; host missing, added or incomplete on recheck | `generation_unknown`, `generation_changed`, `selection_changed`, `hosts_changed` | `collectUpdateObservation` | OB `unknown generation`; `generation`, `selection`, `database`, `missing host`, `new detached host`, `incomplete host recheck` changes |
| S14 | Unknown selection, incomplete or oversized inventory, invalid bound, unknown/incompatible/stale database proof, missing/wrong host proof | Not eligible, no observation | `collectUpdateObservation` | OB bad cases `unknown selection` through `incompatible capability` |
| S15 | A read or probe throws, or is cancelled | `observation_failed` / `cancelled` | `collectUpdateObservation` | OB `read/probe failure: <callback>`, `cancels pending <callback>`, `pre-cancelled and empty complete inventory` |
| S16 | Stale observation from another instance, attempt, revision or phase; unknown phase, intent or outcome | `unknown` with a fixed reason | `projectUpdateStatus` | ST `same-release stale observations from another instance attempt revision or phase cannot show progress`, `unknown phase intent and absent normalized facts produce fixed output without mutation`, `every phase fails closed for failed unknown or missing outcomes` |

## Negative controls

The parent requires that fixture tests fail with verification removed. For
each guard below, removing it in a disposable checkout of the recorded
revision must make the named check fail. Never commit, push or ship such a
mutant. Record the exact edit, the command and the failing test output.

| Guard removed | Check that must fail | Automated at the baseline |
| --- | --- | --- |
| Each refusal in `decideUpdateCompatibility` listed in the test's `guards` | CP `removing refusal guards is caught by the negative cases` (imports each mutant) | Yes, for those twelve reasons |
| `decideUpdateCompatibility`'s other refusals (`release_unknown`, `verification_unknown`, `version_unknown`, `platform_unknown`, `protocol_unknown`, `database_unknown`, `host_protocol_unknown`, `host_capability_unknown`, `host_compatibility_unknown`) | The CP case of the same reason | No: manual mutation |
| Duplicate-key detection in `decodeUpdateManifest` / `Decode` | MJ `rejects duplicate keys including escaped and nested digest members`; MG `TestRefusesAmbiguityAndMalformedFields` | No: manual mutation |
| Exact key set, field patterns, numeric-token check | MJ `refuses unknown, missing and invalid fields without coercion`, `checks numeric tokens before conversion can round invalid identities`; MG `TestRefusesAmbiguityAndMalformedFields` | No: manual mutation |
| Byte bound and shared-backing refusal | MJ `enforces UTF-8, complete JSON, and inclusive byte bound`, `bounds actual bytes and refuses backing that can grow concurrently`; MG `TestByteBound` | No: manual mutation |
| Digest comparison in `verifyUpdatePayload` | PL `empty, truncated, changed and growing streams never succeed` | No: manual mutation |
| Final length check (`total !== byteLength`) | PL `matching digest cannot excuse a shorter stream than the declared length`, `uses actual typed-array bytes rather than overridable size properties` | No: manual mutation |
| Per-chunk size check (`size === 0 \|\| size > limit ...`) | PL `reader chunks larger than the requested bound are refused after one read`; for `size === 0 \|\|`, PE `an empty non-final chunk is refused after one read even when valid bytes follow` | No: manual mutation; see the note below |
| EOF probe (`if (size) throw`) | PL `bytes on the end-of-stream read after a complete payload are refused` | No: manual mutation |
| Each final recheck in `collectUpdateObservation` (generation, candidate, selection, hosts) | OB change case with that reason | No: manual mutation |
| `projectUpdateStatus`'s binding check (instance, attempt, revision, phase) | ST `same-release stale observations from another instance attempt revision or phase cannot show progress` | No: manual mutation |
| `projectUpdateStatus`'s `verifiedIdentity`, `compatibleIdentity` and `selectedIdentity` checks | ST `stage and selection require explicit candidate-bound prerequisite observations`, `matching current and target version alone cannot show completion` | No: manual mutation |
| `projectUpdateStatus`'s `runningIdentity` check | ST `matching current and target version alone cannot show completion` | No: manual mutation |

A trial during preparation (not an execution record) removed each
`collectUpdateObservation` recheck, the payload digest, final-length and EOF
checks, and each `projectUpdateStatus` binding/identity check one at a time:
each made the tests named above fail. Removing the per-chunk size check did
not: the payload suite never finished, because a reader returning empty
chunks then loops. PE now covers the `size === 0 ||` part: its reader returns
one empty non-final chunk and then the valid payload, so with that clause
removed verification succeeds and PE fails at once with `Missing expected
rejection.` (a trial, not an execution record). PL's stalled-reader case
still loops under that mutant, so run PE on its own for the `size === 0 ||`
mutant, and mutate `size > limit` separately and run PL. Run every
mutant under a wall-clock limit (for example
`timeout 90`). A run that times out is not its named check failing; record it
`FAIL` for that row and report the gap on #1297.

MJ and PL assert that a call throws or rejects, mostly without matching the
message. A mutant can therefore still fail for another reason and leave the
test green while the named guard is gone. Record the actual refusal the
mutant produced; a test that stays green with a guard removed is `FAIL` for
that row and a gap to report on #1297, not a pass.

Layer 2 and 3 have their own negative controls once their seams exist:
installing with verification removed, delivering a wrong-version or
tampered artifact, or switching without the update lock must each make a
named check fail. Which checks those are, and any feed authentication they
include, is for #1297's implementation and #1296's decisions. They cannot be specified as commands now; record them `NOT RUN` with
the missing seam as the reason.

## Running layer 1

Layer 1 runs in a disposable checkout of the recorded revision. These are
the repository's existing commands:

```sh
git rev-parse HEAD
node --version
go version
npm ci --ignore-scripts --prefix desktop
node --test --test-concurrency=1 desktop/test/update-*.test.mjs
go test -count=1 ./internal/desktopmanifest
```

Run the negative controls one mutation at a time, each under a wall-clock
limit, in the same disposable checkout, restoring the file with `git checkout -- <file>` between them and
confirming `git status --short` is clean at the end. The hosted Desktop
workflow runs `npm test --prefix desktop` on Linux; record its actual run and
conclusion for the exact revision, and never call a skipped or filtered job a
platform result.

Stop on an unexpected change outside the disposable checkout, a missing tool,
or any step that would need an account, credential, network fetch of a
release, signing or publication. None of those is part of layer 1.

## Blank execution record

Copy this record into the parent's evidence only when executing. Every
result starts `UNRUN`. A result belongs to exactly one candidate identity and
one source revision; a new revision or candidate needs a new record.

| Run field | Value |
| --- | --- |
| Authorization reference (sanitized), date, operator alias | |
| Exact source revision (40 hex) and reconciliation with the baseline | |
| Candidate identity: `updateReleaseIdentity` output, or `none (layer 1 fixtures only)` | |
| Candidate artifacts: name, byte length, SHA-256 per file (layer 2/3 only) | |
| Node, npm, Go, OS/architecture versions | |
| Hosted run identities and conclusions for the exact revision | |
| Private raw evidence inventory; sanitized relative evidence locations | |

Each status cell is `PASS`, `FAIL`, `UNRUN` or `NOT RUN (<reason>)`. Append
the exact command, the observed refusal or result, and the sanitized
evidence location.

| Case | Layer 1: helper | Layer 2: macOS | Layer 2: Windows | Layer 3: macOS feed | Layer 3: Windows metadata |
| --- | --- | --- | --- | --- | --- |
| R1–R5 matching release | UNRUN | UNRUN | UNRUN | UNRUN | UNRUN |
| V1–V7 wrong app/daemon version | UNRUN | UNRUN | UNRUN | UNRUN | UNRUN |
| T1–T9 tampered manifest/payload | UNRUN | UNRUN | UNRUN | UNRUN | UNRUN |
| L1–L7 length/digest mismatch | UNRUN | UNRUN | UNRUN | UNRUN | UNRUN |
| S1–S16 unknown/incompatible schema and host facts | UNRUN | UNRUN | UNRUN | UNRUN | UNRUN |

| Negative control | Mutation (file, guard) | Expected failing check | Observed failure | Status |
| --- | --- | --- | --- | --- |
| CP automated guard mutation | (test's own) | `removing refusal guards is caught by the negative cases` | | UNRUN |
| Each manual guard from the negative-control table | | | | UNRUN |

`PASS` in layer 1 needs the named test's own result at the recorded revision,
not another revision's, a skipped job, or a summary line. Layer 2 and 3 cells
stay `UNRUN` until #1297's implementation and #1296's gate supply the seams
above; then each needs its own authorization, candidate identity and
platform. Never publish credentials, feed URLs, account or device
identifiers, host names or absolute machine paths; keep raw evidence private.

## Repository verification of this document

This preparation changes only this file. Check Markdown structure and its
relative links, `git diff --check`, `gofmt -l .` (empty) and `go vet ./...`.
No repository-wide Markdown checker is configured at the baseline. Hosted
documentation filters may skip runtime and build jobs; that is not Linux or
macOS runtime evidence.
