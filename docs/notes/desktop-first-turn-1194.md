# First local request: reproduced mechanism and bounded acceptance

The reported candidate predates #1161. Its runner decoded `SessionStart`, then
read every newly advertised transcript before committing the batch containing
readiness. A missing transcript therefore discarded readiness and prevented
the first input. An agent that creates that file only after receiving input
cannot break that cycle. #1161 reproduces this with captured adapter output and
permits only a missing, unbound, zero-offset followed source. Previously bound,
unreadable and lost history remain refusals.

The incident's transcript existence was not observed. This reproduced mechanism
is consistent with its recorded readiness and undelivered input; it is not a
claim to have reproduced or established the cause of that live execution.
#1194 also bounds the remaining read/transaction refusals: the existing startup
deadline must run on early-return paths, preserve the request and history, and
produce a safe existing `FailedStart` explanation.

Main does not yet include the desktop implementation. The dedicated macOS
proof composes its exact candidate with reviewed desktop companion
`9bd7db3289e213ebe300c7774ca8b0758739f42d` in disposable scratch only. No desktop
source is imported into the issue branch. Conflicts refuse rather than replace
an owner's hunk. Both inputs, resulting tree, critical source checks, every
source hash and the bounded negative control are recorded. Full candidate and
actual merge-main CI remain separate gates.

The tagged fixture starts through `desktopPrepare` with no root, configuration,
prior task, repository, Discord or login registration. It first verifies the
real local defaults, then explicitly injects one fake adapter. The actual
compiled page submits through native IPC, the task helper, Core and Runner.
The pure fake codec advertises an extra absent source; only its producer's
first input read creates it. Recorded input and actual turn events must show
one completed turn. Reopening after an owned daemon restart must retain the
same attempt/thread, with unchanged input, turn and outbox counters at the
bounded observation. This snapshot does not prove absence of future replay.

A second fresh fixture advertises an unreadable directory as its source. The
unchanged 60-second deadline must produce a retained request and visible normal
failed-start view. Reverting only #1194's diagnostic changes must leave it
creating and fail this assertion. Existing NoText and foreign-scope regressions
remain required. No raw fake environment receipt is printed; child HOME,
TMPDIR, profile and environment are scratch-only and allowlisted.

After observations end, cleanup preserves the synthetic unreadable directory
under another fixture-owned name and creates an empty readable file at its old
path. This lets even the negative-control runner reach the ordinary session
close route. Any resulting cleanup turn is outside acceptance. A successful
owned session close, launcher join, named Go test PASS and absence of skips are
required separately from the expected negative assertion.

The proof uses ordinary standard hosted macOS runners, existing sandbox/CSP and
owned pipe/context cleanup. It invokes no provider, LaunchAgent, login, user
Mac, package, signing or delivery path. A successful run validates its exact
composed source, not device installation, the original incident, or #1072 as a
whole. Unexecuted or skipped checks do not satisfy acceptance.
