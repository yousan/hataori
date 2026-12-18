# macOS signed-release acceptance procedure

Preparation for [#2384](https://github.com/yousan/hataori/issues/2384), the
macOS documentation cut of [#1296](https://github.com/yousan/hataori/issues/1296).
Every result in the record below is **UNRUN**. This procedure neither implements
signing nor completes the parent acceptance. It authorizes no credential use,
Apple account access, purchase, device access, signing, publication or deployment.
Windows verification and updater delivery remain with their existing owners.

## Source baseline and traceability

Inspected merged main: `e87b342646ed92161dc1b856f44cca5d97c7abb5`.
Recheck the following contracts at the eventual tested source SHA; an old
baseline or an open PR is not evidence for a new artifact.

| Contract | Current source and limit |
| --- | --- |
| Signing/distribution authority and order | [#1069](https://github.com/yousan/hataori/issues/1069), [overview §10, desktop decision 9](../design/overview.md#10-decisions), [§7.4 G–J](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl), [#1074](https://github.com/yousan/hataori/issues/1074). Initially unsigned, maintainer-only; signing costs and wider distribution require the maintainer's explicit decision. Step 4 follows [#1073](https://github.com/yousan/hataori/issues/1073). |
| Existing platform evidence | [Desktop README](../../desktop/README.md), overview §7.4 I. The README records limited observations on the Dec 1 `c62f8819` candidate, not signed-release acceptance or verification of later builds. Interactive follow-up remains [#1410](https://github.com/yousan/hataori/issues/1410). |
| Packaging and identity | [package.mjs](../../desktop/scripts/package.mjs), [package.json](../../desktop/package.json). Current implementation uses `@electron/packager` and `hdiutil`, not the design's recommended Forge maker. It explicitly sets `osxSign: false` and `osxNotarize: false`. Electron's framework ad-hoc signature is not Developer ID signing. |
| Manifest checks | [manifest.mjs](../../desktop/src/manifest.mjs), [app startup](../../desktop/src/main.mjs), [daemon metadata](../../cmd/hataori/desktop_metadata.go), [build metadata](../../internal/version/version.go), [helper entry](../../cmd/hataori-desktop-transport/main.go). See G1 for checks the validator does and does not make. |
| DMG contents and private delivery | [DMG staging](../../desktop/scripts/dmg-source.mjs), [Desktop workflow](../../.github/workflows/desktop.yml), [draft delivery](../../desktop/scripts/draft-release.mjs), [draft API guards](../../desktop/scripts/draft-api.mjs). App is `hataori.app` at the DMG root. Only trusted owner tag pushes deliver unsigned files to a maintainer-controlled unpublished draft; PR/main jobs do not upload them for distribution. |
| Hosted proof and review gates | [Hosted check](../../desktop/scripts/hosted-check.sh), Desktop README, [merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md). Scratch fake-agent checks, cross-builds, skipped jobs and green CI do not prove signing or interactive Gatekeeper installation. |

Current architecture names are `arm64` and `x64` (`x64` means Intel x86_64).
The tag `v<version>` supplies the common version. Untagged builds instead use
`0.0.0-dev.<commit>` and are not release candidates for these signed gates.
For each architecture the current output/draft asset names are:

- `hataori-<version>-<arch>.dmg`
- `hataori-<version>-<arch>.dmg.sha256`
- `hataori-<version>-<arch>-manifest.json` (draft asset name for the resource manifest)

Inside `hataori.app/Contents/Resources/` are `desktop-manifest.json`, `hataori`
(the daemon), and `hataori-desktop-transport` (the helper). The window executable
is `Contents/MacOS/hataori`; its name must not be confused with the daemon.

## Parent criteria and required evidence

| #1296 macOS clause | Gate and prerequisites | Required outcome | Evidence fields |
| --- | --- | --- | --- |
| Explicit funding/distribution decision and configured credentials, without disclosure | G0: maintainer decision, completed #1073 order, authorized operator/device and credential custodian | References establish approval and secure configuration for this candidate; no secret is read or exposed in the record | Decision/dependency links, authorization scope, configuration attestation reference, reviewer and time |
| Packages/manifests agree on version/provenance; unsigned stays private | G1: trusted build/tag, exact-source assets, G0 authority for signed execution | Source, versions, architecture and all final bytes agree; current unsigned delivery remains unpublished and maintainer-only | Full candidate tuple, build/workflow/tag references, manifests, metadata and computed digests |
| Signed artifacts pass platform verification | G2: G1 static identity checks, reviewed signing implementation and approved public signing identity | DMG, app, nested Electron code, daemon and helper pass verification with the expected Developer ID identity | Per-item digest/identity/signature verification, timestamp/runtime/entitlement observations, exits and scrubbed logs |
| macOS notarization before wider distribution | G3: G2 verification evidence, authorized notary operation and reviewed pipeline | Accepted notary result covers the candidate; ticket evidence and final checksum are reconciled | Submission-to-artifact mapping, accepted result/log review, ticket validation, pre/post-stapling digests |
| Gatekeeper installation before wider distribution | G4: G1–G3 complete, authorized clean real Mac and private quarantine-preserving delivery | Default Gatekeeper permits installation and first launch of that exact signed candidate without bypass | Mac OS/build/CPU, quarantine/delivery evidence, assessment and Finder observations, installed identity and evidence references |

## Result rules and prerequisites (G0)

Preparation can land independently of the open parent issues. Execution cannot:
retain the [#1073 → #1074 order](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl),
the maintainer's funding/distribution decision, authorized Apple membership and
configured signing credentials, and separate permission for the operator's real
Mac and private test environment. Record references or a custodian's attestation
that credentials are configured, never their contents. Do not export/copy keys,
print passwords/tokens, dump the environment or Keychain, or put secrets on a
command line. Missing authority leaves dependent checks UNRUN with a hold reason.

Use one new record per source SHA, architecture and final artifact SHA-256;
repeat for both architectures on matching authorized Macs. Keep OS/tool versions,
ordinary GUI-user context, approved device alias, test time and online/offline
conditions. A hosted runner is not interactive real-Mac acceptance. Use only a
disposable test account/instance with no production configuration or real work;
installation or launching must not attach to another instance. Account/setup
inputs and any login checks require their own existing authorization. Reserve a
separate authorized fresh installation environment for G4: G1–G3 preflight,
including app diagnostics and CLI policy assessments, runs in the validation
environment only. Record both environment aliases and their isolation evidence;
prior execution/assessment must not carry into G4. If that separation cannot be
established, keep G4 UNRUN rather than resetting system trust state.

Each later result must carry the full G1 tuple, or reference its immutable record
ID and tuple digest. A missing/wrong source, architecture, artifact checksum or
app/daemon/helper version prevents PASS, even if a platform command succeeds.
Record observed mismatches as FAIL; unavailable seams/authority are UNRUN with
an explicit blocker. Do not turn an unexecuted check into PASS or treat a skip
as success. A changed artifact/source/architecture invalidates dependent results;
retain the old record and start a new one. A PASS for one gate or architecture
never closes #1296, the Windows gates, or authorizes distribution.

## Artifact identity (G1)

Collect G1 static identity and G2/G3 verification evidence before executing the
G1 diagnostics. Then complete the version checks and finalize gate results.
This ordering allows verification of unexecuted code; no gate may be recorded
PASS while any required candidate identity field is still missing.

1. The operator obtains the candidate through the authorized private route and
   records the exact trusted tag, resolved 40-hex source SHA, build/workflow
   revision, run/job URLs and architecture. Verify their agreement independently
   of filenames and the manifest. A checksum delivered beside an untrusted file
   alone cannot prove provenance. Record the release's unpublished/private
   delivery status; do not create a tag, upload or publish from this procedure.
2. Compare the computed SHA-256 of the received final DMG with the trusted
   checksum and exact filename. Record the manifest asset's digest too. Recheck
   the DMG's integrity (the current packager uses `hdiutil verify`) and inspect
   its `hataori.app` in an operator-owned read-only mount. Record the mounted
   app's identity; do not run it before G2/G3 verification. Mount/unmount commands
   and temporary locations must come from the approved operator environment,
   not guesses about a device name or a shared mount point.
3. Compare the embedded manifest byte-for-byte with the delivered manifest and
   record `format`, `version`, `commit`, `platform`, `arch`, `schema`,
   `control_protocol`, `host_capability` and both `files` digests. Current
   `verifyManifest(resources, version, arch)` requires format 1, `darwin`, exact
   version/arch, a 40-hex commit, positive schema, a numeric control-protocol
   version, `input-batch-v1`, and exactly the two bundled executable names.
   It checks each executable's hash, regular-file status, single link,
   executable bits and absence of group/other write bits. Repeat these checks
   against the final bundle; compare `commit` to the trusted source separately:
   the validator checks its syntax, not equality to an independently pinned SHA.
4. Independently inspect the actual Mach-O CPU slices of the final app's
   `Contents/MacOS/hataori` and nested Electron code, daemon and helper. Apple's
   [architecture inspection](https://developer.apple.com/documentation/apple-silicon/building-a-universal-macos-binary)
   uses `lipo -archs` on each executable path. Require the window executable's
   actual architecture to match this architecture-specific package: `arm64`
   for manifest `arm64`, `x86_64` for manifest `x64`. Nested code must contain
   the required native slice and match the reviewed packaging inventory. Record
   per-item slices and hashes; missing/wrong app or nested architecture is FAIL.
   Do not infer Electron architecture from the host CPU, a version string,
   matching Go binaries or successful execution through Rosetta.
5. After platform verification, in the separate validation environment only,
   use the existing window diagnostic
   `"$candidate_app/Contents/MacOS/hataori" --desktop-build-version` and bundled
   daemon diagnostic `"$candidate_resources/hataori" desktop metadata`, where
   the operator sets both paths to this candidate only. These do not start a
   daemon or select a real root. Require window runtime/package version =
   manifest version = daemon metadata version = tag without `v`; require daemon
   commit/schema/control protocol/host capability = manifest. Record bundle
   identifier `io.hataori.desktop` and app version metadata; packaging uses
   `appVersion`/`buildVersion` and stamps the staged package version. The source
   `desktop/package.json` value `0.0.0` is not the packaged release version.
6. The helper has no standalone version/metadata command: do not invent
   `hataori-desktop-transport --version` or run its relay against a real root.
   Inspect both Go binaries' embedded build information with `go version -m`
   on their candidate paths for clean VCS revision and target architecture
   (`GOARCH=amd64` corresponds to manifest `x64`; `arm64` is unchanged).
   Require `GOOS=darwin` and agreement with the trusted source/architecture.
   This is provenance evidence, not a helper release-version diagnostic:
   the current `-trimpath` build does not record the version linker setting
   there. Although the packager sets the same version for both binaries, a
   reviewed helper-version observation seam is still missing under #1296.
   Until supplied and checked against the manifest version, leave G1 UNRUN;
   do not infer PASS from its filename, build command or daemon version.

Signing the Go binaries changes their hashes; signing/stapling/repacking can
change the DMG checksum. The current script hashes unsigned binaries and has no
signed-output manifest/checksum stage. #1296 must define and prove that ordering:
manifest hashes must cover the final bundled binaries, the manifest must be
inside the sealed app, and the delivered checksum must cover the final shipped
DMG. Do not repair a signed bundle or edit a manifest/checksum by hand to pass.
Keep the submitted pre-stapling digest distinct from the final delivery digest
and require a reviewed build record linking both; they need not be identical.

## Platform signature verification (G2)

This gate awaits #1296's reviewed Developer ID pipeline; the current unsigned
outputs cannot satisfy it. The eventual operator must inventory the DMG, app,
Electron nested executables/frameworks, daemon and helper, with per-item hashes
and public signer identifiers. The pipeline must define the expected identity,
code identifiers, hardened runtime and approved entitlements for those items;
this document supplies no signing options or entitlement exceptions.

Apple's [notarization prerequisites](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)
require Developer ID signing, hardened runtime and secure timestamps for the
applicable code, with no debug `get-task-allow` entitlement. Follow the reviewed
item inventory rather than accepting the app's outer signature alone.

For each applicable candidate item, use the verification/display forms in
Apple's [signature diagnostics](https://developer.apple.com/documentation/security/resolving-common-notarization-issues):
`codesign -vvv --deep --strict "$candidate_item"` and
`codesign -dvv "$candidate_item"`. Record exit status, scrubbed output,
public signing identity and secure timestamp, plus the reviewed observations
of runtime flags/entitlements. Require the expected Developer ID Application
identity and valid nested signatures. Ad-hoc/local development signatures,
a successful display alone, or a different signer are insufficient. Unexpected
identity or verification failure is FAIL. No re-signing or bypass is a remedy
within this procedure.

## Notarization (G3)

The repository has no notary submission, log retrieval or ticket validation
entry point. #1296 must provide reviewed invocations and a submission-to-source/
architecture/checksum record before this gate can execute. This document does
not invent a `make signed` command, credential profile or workflow secret name.

Apple's [custom workflow](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow)
distinguishes upload from acceptance and ticket attachment. The authorized
operator records the submission ID, submitted artifact digest, final accepted
status, log review (including warnings), covered code identities, and ticket
validation evidence for the distributed container. Pending/invalid/rejected
status cannot pass. An accepted submission for another digest cannot pass.

The eventual pipeline must specify ticket attachment/validation targets and
how they bind the embedded app and final DMG. Do not assume a standalone helper
can carry a stapled ticket or require one on it. Use Apple's
[distribution-container guidance](https://developer.apple.com/documentation/xcode/packaging-mac-software-for-distribution)
for the DMG and preserve the G1 pre/post-stapling mapping. A notary service result
alone does not prove installation or offline ticket availability; record the
actual tested network conditions. Missing ticket observation/invocation or
unreviewed checksum changes leave this gate UNRUN with the exact missing seam.

## Gatekeeper installation (G4)

Use the later authorized clean real Mac, ordinary GUI user, default Gatekeeper
policy and a private delivery method that preserves download quarantine. Record
the actual delivery method, quarantine observation, OS/build/CPU, architecture,
network conditions and whether that candidate was previously assessed. Local
build launch, a reused approval/cache, or a transfer without quarantine does not
prove the intended first-install behavior. Missing clean/quarantine observation
needs an approved environment/seam; do not clear system caches to manufacture it.

After G1–G3 in the separate validation environment, open the exact DMG in
Finder in the fresh G4 environment, install its `hataori.app` to the approved
disposable location and launch
that installed copy through Finder. Record any normal first-download confirmation,
expected developer identity, successful opening of the app's first screen, and
any rejection/dialog/crash. Recheck the installed app/manifest/binary identity
against G1 and repeat signature verification there; record the original DMG
checksum with all observations. Only after recording that first Finder launch,
record the CLI assessment of the installed app using Apple's
[assessment example](https://developer.apple.com/documentation/security/resolving-common-notarization-issues)
(`spctl -vvv --assess --type exec "$candidate_app"`, with this path now naming the
installed copy). Do not run a CLI assessment or G1 app diagnostic in G4 before
its first Finder launch: prior execution/evaluation may change approval/cache
state. A later successful CLI assessment does not replace that first-launch
evidence or erase a Finder rejection.

Do not remove quarantine, disable Gatekeeper/SIP, use an override/open-anyway
path, self-sign, or change trust settings. A security rejection is FAIL; stop and
refer it to #1296. An unsigned maintainer install with an override is not signed
Gatekeeper acceptance. Record online installation and any separately required
offline/ticket test independently; do not infer offline acceptance from an
online launch. Device effects and cleanup are limited to the authorized test
installation/owned processes; preserve all unrelated data and instances.

GUI login/Keychain, login startup, notifications, sleep/wake, completed turns,
upgrade/recovery and the Windows platform remain their existing separate gates.
The limited historical observations in the README/overview remain unchanged.

## Empty evidence record

Copy once per architecture/candidate; leave every result UNRUN until authorized
execution. All evidence references must identify the exact candidate tuple and
be scrubbed before public posting. Keep raw output private; public evidence
contains no local absolute paths, device/user IDs, account credentials, login
links or tokens. Public signing identifiers may be compared privately with an
approved identity reference and represented by that reference in the summary.

```text
Record ID / immutable tuple digest:
Procedure baseline / tested procedure revision:
Operator / reviewer aliases; execution time:
Maintainer funding/distribution decision reference:
#1073 completion/order reference; #1296 execution authorization:
Credential configuration attestation reference (no secret values):
Authorized validation and fresh-install environment aliases / separation evidence:
Authorized device references; ordinary GUI user:
OS version/build / CPU / Node, Go, Electron, Xcode and verification tool versions:
Private delivery reference / unpublished status / quarantine observation:

Candidate tuple (required for every gate result):
  repository / trusted stable tag / exact source SHA / clean build evidence:
  workflow revision / run and architecture job references:
  architecture (arm64 or x64) / final DMG filename / SHA-256:
  submitted artifact SHA-256 / final-stapling mapping evidence:
  delivered and embedded manifest SHA-256 / byte equality evidence:
  manifest format/platform/arch/version/commit:
  manifest schema/control_protocol/host_capability:
  window runtime/package/bundle versions and identifier:
  window and nested-code Mach-O slices / hashes / expected-architecture comparison:
  daemon version/commit/schema/control_protocol/host_capability:
  helper version/VCS/build observation evidence:
  final daemon and helper hashes / manifest.files equality evidence:

Gate | Result | Candidate record/tuple | Evidence references / observations / hold
G0 authority, order, credential/device prerequisites | UNRUN | |
G1 source, architecture, final artifact and version identity | UNRUN | |
G2 DMG/app/nested code/daemon/helper signatures | UNRUN | |
G3 accepted notarization, reviewed log and ticket mapping | UNRUN | |
G4 quarantined default-Gatekeeper installation/first launch | UNRUN | |

G2 per-item inventory (path alias/hash/public signer reference/identifier):
G2 verification and display exits; timestamp/runtime/entitlement evidence:
G3 submission ID/status/log review; submitted digest/ticket validation evidence:
G4 quarantine/default-policy/clean-state evidence; no-prior-execution/assessment proof:
G4 post-Finder CLI assessment exit/output:
G4 Finder install/first-launch evidence; installed identity/signature recheck:
G4 online/offline conditions and separately scoped observations:
Outstanding blockers / missing invocation or observation seam / owning issue:
Independent implementation/provider/authority review references:
Final-head CI references / landing gate / exact actual-main CI references:
Parent #1296 disposition and maintainer release decision reference:
```

Current missing seams are the approved signing identity/pipeline and nested
inventory, final signed-binary manifest/hash ordering, notary submission/log/
ticket invocations and provenance mapping, and the authorized clean quarantined
real-Mac observation route. Helper identity must remain a hold if build metadata
cannot establish it. Resolving these is parent implementation/execution work,
not a prerequisite or authorization introduced by this documentation cut.

Keep the parent's applicable independent, provider/Claude and separate authority/
privacy reviews, repository merge checks, exact final-head and actual-main CI,
and release approval. Until those distribution gates pass, unsigned delivery
remains private, unpublished and maintainer-only; this record grants no release
or updater authority.
