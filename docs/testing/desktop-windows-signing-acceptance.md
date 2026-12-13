# Windows signed-release acceptance procedure

Preparation for [#2385](https://github.com/yousan/hataori/issues/2385), the
Windows documentation cut of [#1296](https://github.com/yousan/hataori/issues/1296).
Every result in the record below is **UNRUN**. This procedure neither implements
Windows packaging or signing nor completes the parent acceptance. It authorizes
no certificate use or purchase, account or platform access, signing, upload,
publication, installation, WSL change or deployment. macOS verification and
updater delivery remain with their existing owners.

The Windows app is a Windows window around a **Linux** daemon that runs inside
WSL 2 ([§7.4 B](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl),
[desktop decisions 6 and 7](../design/overview.md#10-decisions)). A Windows
package therefore carries two kinds of artifact: Windows executables, which
Authenticode can sign, and Linux ELF binaries, which it cannot. Nothing in this
procedure establishes, or may be read as establishing, a native Windows daemon.

## Source baseline and traceability

Inspected merged main: `ee528cd431748d0aec88b560513e8c06f9f4eec9`.
Recheck the following contracts at the eventual tested source SHA; an old
baseline, an open PR or a design recommendation is not evidence for a new
artifact.

| Contract | Current source and limit |
| --- | --- |
| Signing/distribution authority and order | [#1069](https://github.com/yousan/hataori/issues/1069), [overview §10, desktop decisions 6, 8 and 9](../design/overview.md#10-decisions), [§7.4 G–J](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl), [#1074](https://github.com/yousan/hataori/issues/1074). Initially unsigned and maintainer-only; a Windows code-signing certificate costs money and wider distribution requires the maintainer's explicit decision. Step 4 follows [#1073](https://github.com/yousan/hataori/issues/1073). |
| Windows app and installer | **Not implemented.** #1073 is open. §7.4 H recommends an Electron Forge Squirrel.Windows per-user installer `.exe`, initially x64, bundling the matching Linux daemon and release manifest. These are requirements, not existing behavior. |
| Packaging and identity | [package.mjs](../../desktop/scripts/package.mjs) runs only when `process.platform` is `darwin` and `CI` is `true`; it is meant for a disposable hosted macOS runner but does not check the runner's identity. It writes `platform: 'darwin'`. It uses `@electron/packager` ([package.json](../../desktop/package.json)); no Squirrel maker, Windows icon, Authenticode step or Windows output exists. |
| Manifest checks | [manifest.mjs](../../desktop/src/manifest.mjs) and the [update manifest decoder](../../desktop/src/update-manifest.mjs) accept only `platform: 'darwin'`. [update-compatibility.mjs](../../desktop/src/update-compatibility.mjs) builds a release identity for `darwin` or `linux`, but nothing produces a Windows package manifest. [App startup](../../desktop/src/main.mjs) refuses any platform other than packaged macOS. |
| Daemon and helper identity | [daemon metadata](../../cmd/hataori/desktop_metadata.go) (`hataori desktop metadata`), [build metadata](../../internal/version/version.go), [helper entry](../../cmd/hataori-desktop-transport/main.go). The helper has no version command. |
| WSL relay | The `desktop-relay` subcommand in §7.4 B is a proposed command; it does not exist. §7.4 I records only read-only version/pipe checks from 2026-11-27, not a relay, installer or cross-user result. |
| Private delivery | [Desktop workflow](../../.github/workflows/desktop.yml), [draft delivery](../../desktop/scripts/draft-release.mjs), [draft API guards](../../desktop/scripts/draft-api.mjs). `desktop-inputs` and `desktop-check` run on Linux; packaging (`desktop-macos`) and draft delivery (`desktop-tagged-draft`) target macOS only, and `draft-release.mjs` requires a hosted macOS tag build. No Windows job exists. |
| Review and merge gates | [Merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md). Green CI, a skipped job or a hosted Windows build does not prove signing, installation or WSL behavior (§7.4 I: hosted Windows CI cannot promise a usable nested WSL 2). |

Architecture names follow the current manifests: `x64` and `arm64`. The design's
first Windows package is `x64`; its Windows executables must be x64 PE images
and its bundled Linux daemon and helper `GOOS=linux`, `GOARCH=amd64` ELF
binaries. Any other pairing is a wrong architecture unless the reviewed #1073
implementation adds and documents it. The tag `v<version>` supplies the common
version; untagged `0.0.0-dev.<commit>` builds are not release candidates.

Windows asset names, the installed layout and the Windows manifest shape do not
exist yet. Take them from the reviewed #1073/#1296 implementation at the tested
SHA and record them; do not guess them from the macOS names.

## Parent criteria and required evidence

| #1296 Windows clause | Gate and prerequisites | Required outcome | Evidence fields |
| --- | --- | --- | --- |
| Explicit funding/distribution decision and configured certificate, without disclosure | W0: maintainer decision, #1073 implementation and device acceptance, private unsigned-delivery policy, authorized operator, Windows device and disposable WSL distribution, certificate custodian | References establish approval and secure configuration for this candidate; no certificate material or secret is read or exposed | Decision/dependency links, authorization scope, custodian attestation reference, environment aliases, reviewer and time |
| Packages/manifests name the same app/daemon version and provenance; unsigned stays private | W1, before installation: trusted tag build, exact-source assets, reviewed Windows manifest | Source, architecture, checksums, manifest version and commit, and the Linux binaries' build settings agree with the trusted tag; unsigned delivery stays unpublished and maintainer-only. The running versions are compared in W3 | Full candidate tuple, build/workflow/tag references, manifests, build settings, computed digests |
| Signed artifacts are verified | W2: W1 PASS, reviewed signing pipeline and approved public signer identity | Every Windows executable in the reviewed inventory carries a valid, timestamped Authenticode signature from the expected signer; Linux binaries are bound by the signed package's manifest. The installer is verified before installation; contained items before installation through a reviewed inspection seam, or on the installed copies in W3 step 4 | Per-item digest, signer reference, timestamp, verification exit and scrubbed output |
| Installation verified on the platform | W3: W1 PASS, W2 PASS for the installer, authorized disposable Windows user and WSL distribution | The exact signed installer installs per user, the installed copies match W1/W2, and the window, the bundled Linux daemon and the helper report the manifest version, with no WSL setting changed | Windows/WSL versions, delivery and Mark-of-the-Web observation, installer and first-launch observations, installed identity rechecks, runtime versions, before/after WSL state |

## Result rules and prerequisites (W0)

Results are PASS, FAIL or UNRUN. Preparation can land independently of the open
parent issues. Execution cannot: it waits for the
[#1073 → #1074 order](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl),
#1073's implementation and maintainer device acceptance, the maintainer's
signing, funding and distribution decision, the private unsigned-delivery policy
in force for the candidate, and separate permission for the operator's Windows
device and disposable WSL distribution. Missing authority leaves dependent
gates UNRUN with the hold reason.

Record references or a custodian's attestation that the certificate is
configured, never the certificate, its private key, PIN, password, token,
store export or signing-service credentials. Do not dump the environment or
certificate stores, put secrets on a command line, or record a signing command.
This procedure does not sign, buy, enroll, import or upload anything.

Gate order: W1 and the installer's W2 verification are static checks on the
delivered files, made before anything from the candidate is installed or run.
W3 starts only when W1 is PASS and the installer's W2 verification is PASS.
W2 becomes PASS only when every inventory item has been verified, before
installation through a reviewed read-only inspection seam or on the installed
copies in W3 step 4; until then it stays UNRUN. The runtime versions (W3 steps
5 and 6) complete the parent's version clause together with W1; neither alone
satisfies it.

Use one new record per source SHA, architecture and final installer SHA-256.
Each later result carries the full W1 tuple or references its immutable record
ID and tuple digest. A missing or wrong source, architecture, checksum or
app/daemon/helper version prevents PASS even if a platform command succeeds.
A changed artifact, source or architecture invalidates the dependent results;
keep the old record and start a new one. A PASS for one gate never closes
#1296 or the macOS gates and never authorizes distribution.

### Refusals

Stop at the first of these and record it; none has a workaround in this
procedure.

| Condition | Result | Operator action |
| --- | --- | --- |
| No approved signer identity, custodian attestation or signing pipeline (missing certificate) | W0, W2, W3 UNRUN | Name the missing reference. Do not self-sign, use a test or development certificate, or verify against a substitute. |
| A candidate presented as signed carries no signature, or an item from the reviewed inventory is unsigned | W2 FAIL | Do not install it. |
| Installer, checksum, manifest, bundled Linux daemon or helper, or a named update package is absent from the private delivery (missing artifact) | W1 UNRUN | Name the missing file. Do not rebuild locally, take a file from another run, or substitute a similar name. |
| Windows executable not x64 PE, Linux binary not `linux/amd64` ELF, manifest `arch` different, or a candidate for a different architecture than the Windows device (wrong architecture) | W1 FAIL | Do not install it. An installer's own architecture refusal is a #1073 criterion and is observed only through a reviewed seam. |
| Tag, source SHA, workflow run, checksum, manifest, version or signer disagree, or the delivery route is not the authorized private one (mismatched provenance) | W1 or W2 FAIL | Do not install it. Do not edit a manifest or checksum, re-sign or repack to make it match. |
| A Windows-native daemon executable is in the package, or a result depends on one | W1 FAIL | Record it. Windows-native daemon work is the separate optional step 5 ([#1075](https://github.com/yousan/hataori/issues/1075)). |

## Artifact identity (W1)

W1 is static: it runs nothing from the candidate and installs nothing.

1. The operator obtains the candidate through the authorized private route and
   records the trusted tag, resolved 40-hex source SHA, workflow revision,
   run and job URLs, architecture and the release's unpublished status. Check
   their agreement independently of filenames and the manifest: a checksum
   delivered beside a file is not provenance by itself. Do not create a tag,
   upload or publish from this procedure.
2. Compute the SHA-256 of the received installer and every other delivered
   file, and compare with the trusted checksums and exact filenames from the
   reviewed asset list.
3. Record every field of the delivered Windows manifest. Today's macOS manifest
   carries `format`, `version`, `commit`, `platform`, `arch`, `schema`,
   `control_protocol`, `host_capability` and `files` digests for `hataori` and
   `hataori-desktop-transport`; the Windows shape must say both the Windows app
   architecture and the bundled Linux binaries' platform and architecture. Until
   the reviewed implementation defines that shape and its validator, W1 stays
   UNRUN. Compare `commit` to the trusted source separately: the current
   validator checks only its syntax.
4. Before installing, inspect the installer's content inventory through a
   reviewed, read-only seam if #1073/#1296 supplies one; otherwise the
   inventory is checked on the installed copy in W3 step 4, and W2 for the
   contained items waits for it. Require exactly the reviewed inventory, including
   the embedded manifest, the Linux daemon and helper, and no Windows daemon.
5. Check architecture from the files themselves, not the host CPU, a filename,
   a version string or successful execution: the PE machine type of each Windows
   executable, and `GOOS`/`GOARCH` of the Linux binaries. `go version -m` on the
   two Linux binaries, run read-only on a separate validation machine, reports
   their embedded build settings; require `GOOS=linux`, `GOARCH=amd64` for `x64`,
   and a clean VCS revision equal to the trusted SHA. Each Linux binary's SHA-256
   must equal its manifest digest.
6. Static versions must agree: manifest version = tag without `v`, the Linux
   binaries' VCS revision = manifest `commit` = trusted SHA, and any version
   metadata the reviewed package defines for its Windows files = manifest
   version. The helper's `go version -m` build settings are provenance
   evidence, not a version: the `-trimpath` build does not record the version
   linker setting. Running versions are W3's (steps 5 and 6).

Authenticode signing changes the bytes of each signed PE file, and signing the
installer changes its checksum. #1296 must define and prove the order: sign
the Windows executables, then build the package whose manifest covers the
final bundled Linux binaries, then sign the installer, then compute the
delivered checksum. Do not edit a signed file, manifest or checksum by hand.

## Signature and signer verification (W2)

This gate waits for #1296's reviewed signing pipeline; the current outputs
(none for Windows) cannot satisfy it. The pipeline must name the expected
public signer identity, the timestamp requirement and the inventory of items
that must be signed: at least the installer `.exe`, the window executable and
any Windows updater or helper executable the installer contains. This document
supplies no signing options or certificate requirements beyond those.

For each signed item, on the separate validation machine, record a read-only
verification. Microsoft documents two forms:

- [`Get-AuthenticodeSignature`](https://learn.microsoft.com/powershell/module/microsoft.powershell.security/get-authenticodesignature)
  `-FilePath "$candidate_item"`: record `Status`, `StatusMessage`, the
  `SignerCertificate` subject, thumbprint and validity, and the
  `TimeStamperCertificate`.
- [SignTool](https://learn.microsoft.com/windows/win32/seccrypto/signtool)
  `signtool verify /pa /all /v "$candidate_item"`, if SignTool is already part
  of the approved validation environment: record the exit status and scrubbed
  output.

Verify the installer before installation, and each contained item before
installation if a reviewed read-only inspection seam reaches it; otherwise
verify it on the installed copy in W3 step 4 and record the result here.
Require `Valid` status, the expected signer, a timestamp, and the item's digest
from W1. An unsigned item from the inventory, `NotSigned`, `HashMismatch`,
`NotTrusted`, an unexpected signer or a missing timestamp is FAIL. A signature
on the installer alone does not prove the contents it installs: recheck the
installed copies in W3.

Authenticode does not cover the Linux ELF daemon and helper. Their integrity
rests on the manifest digests inside the signed package, rechecked against the
copies that actually run inside WSL (W3 step 6). If the reviewed pipeline
cannot show that the manifest itself is inside signed content, W2 stays UNRUN
with that missing seam.

## Installation verification (W3)

### Authorized disposable setup

The operator provides, through their own authorized route, a Windows device,
an ordinary Windows test user, and a disposable WSL 2 distribution and Linux
user used for nothing else: no production configuration, real work or real
accounts. This procedure contains no command to install WSL, import, export,
unregister, terminate or set a default distribution, or edit `wsl.conf`,
`.wslconfig`, Windows Security, SmartScreen or Defender settings. Device effects
and cleanup are limited to the authorized test installation and the
operator's own processes.

1. Before installing, record read-only state: Windows version and build,
   `wsl.exe --version`, `wsl.exe --status` and `wsl.exe --list --verbose`
   ([WSL basic commands](https://learn.microsoft.com/windows/wsl/basic-commands)).
   Their output is UTF-16LE (§7.4 I). Record the selected distribution's WSL
   version (it must be 2) and the default distribution, using aliases in the
   public record.
2. Deliver the installer by the authorized private route and record whether it
   carries the Mark-of-the-Web (the `Zone.Identifier` stream). A copy without
   it does not show the intended download behavior; do not add or remove it.

### Expected installation

3. Run the exact installer as the ordinary test user. Record every prompt. A
   per-user installer is expected (§7.4 H); an administrator prompt, a WSL
   installation, a reboot request or a setting change is FAIL. Record any
   SmartScreen dialog and the publisher it names. Do not choose "Run anyway",
   unblock the file or change SmartScreen to proceed: a reputation warning
   for a valid expected signer leaves W3 UNRUN for the maintainer's decision
   under #1296, and a warning naming another or no publisher is FAIL.
4. Record the installed location as the installer reports it; do not guess a
   path. Recheck the installed window executable and every installed inventory
   item against W1 and W2: digests, signatures, the embedded manifest, and the
   absence of a Windows daemon. Record the signature verification of each item
   W2 could not reach before installation under W2.
5. Launch the installed app through the Start menu or the shortcut the
   installer created, and record its first screen. Record the installed
   window executable's `--desktop-build-version` output, which must equal the
   manifest version; the option exists in [main.mjs](../../desktop/src/main.mjs)
   but has never run in a Windows package **(unverified)**. Its first-run WSL checks are
   #1073 work: missing WSL, WSL 1, a missing distribution or user must give an
   actionable error and change nothing. Select only the disposable distribution
   and user, explicitly.
6. Confirm inside the disposable distribution that the Linux daemon the app
   runs has the W1 manifest digest, and that its `hataori desktop metadata`
   output matches the manifest: version, commit, schema, control protocol and
   host capability. The command prints these without opening an instance. The
   helper has no version command; do not invent one or run its relay against
   a real root. Its version needs a reviewed observation too. This needs a reviewed seam that names where the
   installed Linux binaries live and how the operator may observe them; none
   exists, so this step stays UNRUN. When it exists, run only through an
   argument array such as `wsl.exe --distribution <disposable> --user <test-user>
   --exec <installed-daemon> desktop metadata`, never through a shell string.
7. After installation and first launch, repeat step 1. The default
   distribution, the distribution list and each distribution's WSL version must
   be unchanged. Any change is FAIL.

A working window means the WSL app works; it never shows that the daemon runs
natively on Windows. Relay, keeper, logoff, cross-user and update behavior are
#1073 and updater gates, not part of this procedure. Uninstallation is in scope
only to the extent #1073's reviewed uninstaller defines it, and it must keep
instance data and WSL settings; record it there.

## Empty evidence record

Copy once per architecture and candidate; leave every result UNRUN until
authorized execution. Public evidence contains no local absolute paths, device
or user IDs, distribution names, account credentials, certificate material or
tokens; keep raw output private and refer to it by reference.

```text
Record ID / immutable tuple digest:
Procedure baseline / tested procedure revision:
Operator / reviewer aliases; execution time:
Maintainer signing/funding/distribution decision reference:
#1073 implementation and device acceptance reference; #1296 execution authorization:
Private unsigned-delivery policy reference / unpublished status:
Certificate custodian attestation reference (no certificate material):
Windows device, test user, disposable distribution and Linux user aliases:
Validation machine alias / Windows, PowerShell, SignTool, Go versions:

Candidate tuple (required for every gate result):
  repository / trusted stable tag / exact source SHA / clean build evidence:
  workflow revision / run and job references:
  architecture / installer filename / SHA-256:
  other delivered files / SHA-256 / reviewed asset list reference:
  delivered and embedded manifest SHA-256 / byte equality evidence:
  manifest fields (format, version, commit, platform, arch, Linux platform/arch,
    schema, control_protocol, host_capability, files):
  Windows executables: PE machine type / SHA-256:
  Linux daemon and helper: GOOS / GOARCH / VCS revision / SHA-256 = manifest:
  static version metadata of the Windows files (if the package defines it):
  inventory check: no Windows daemon present:

Gate | Result | Candidate record/tuple | Evidence references / observations / hold
W0 authority, order, certificate, device and distribution prerequisites | UNRUN | |
W1 static source, architecture, checksum, manifest and build identity | UNRUN | |
W2 Authenticode signature, signer and timestamp of every inventory item | UNRUN | |
W3 per-user installation, installed identity, running versions, WSL unchanged | UNRUN | |

W2 per-item inventory (alias / SHA-256 / status / signer reference / timestamp):
W3 WSL state before (versions, distribution list, default, selected version):
W3 delivery route / Mark-of-the-Web observation:
W3 installer prompts / SmartScreen dialog and publisher / administrator or reboot request:
W3 installed location (alias) / installed identity and signature rechecks:
W3 first screen / window --desktop-build-version / first-run WSL selection:
W3 Linux daemon digest and desktop metadata inside the disposable distribution:
W3 helper version observation (or the missing seam):
W3 WSL state after / comparison:
Refusals met (condition / gate / result):
Outstanding blockers / missing seam / owning issue:
Independent implementation, provider and authority review references:
Final-head CI references / landing gate / exact actual-main CI references:
Parent #1296 disposition and maintainer release decision reference:
```

## Missing implementation seams

These are parent implementation work under #1073 and #1296, not prerequisites
or permissions introduced by this document:

- A Windows package: a Windows packaging path, a Windows job in the Desktop
  workflow, Windows draft delivery and a reviewed asset list.
- A Windows manifest shape and validator naming the Windows app architecture
  and the bundled Linux binaries' platform and architecture, and app startup
  that accepts it.
- The signing pipeline: the approved signer identity, the inventory of signed
  items, the timestamp requirement, and the sign-then-manifest-then-checksum
  order, with evidence that the manifest lies inside signed content.
- A read-only way to inspect the installer's contents before installing.
- The WSL relay (`desktop-relay`) and first-run WSL selection, and a reviewed
  seam naming where the installed Linux binaries live and how to observe their
  digest and `desktop metadata` inside the distribution.
- A helper version observation.
- The maintainer's decision on a SmartScreen reputation warning for a valid
  signer.

Keep the parent's independent, provider/Claude and separate authority/privacy
reviews, repository merge checks, exact final-head and actual-main CI, and
release approval. Until those gates pass, unsigned delivery remains private,
unpublished and maintainer-only; this record grants no release or updater
authority.
