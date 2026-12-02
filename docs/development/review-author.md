# Author provenance for review routing

Work in progress for #1248; this document does not activate review routing.
Existing review coverage remains in effect until #1249 demonstrates the new
route and its owner records the cutover.

## Existing integration

The runtime launches a session with its registered adapter and persists that
identity in `sessions.agent`. The current `ThreadInfo.Agent` view describes
only the current session. Session model names and agent output are not sources
of author identity. Previous sessions remain relevant after a provider switch.

Workers create pull requests using their own GitHub tools. The daemon has no
pull-request creation hook. Its forge interface and transport are read-only;
neither the supervisor nor that transport gains a label-writing capability.
The shared GitHub account is not evidence of which provider implemented a PR.

## Source boundary

The owner-side source reader opens the existing state database with `mode=ro`
and reads the thread's repository/workspace plus every session's registered
adapter in one transaction. It never loads instance configuration, migrates
the database or contacts the daemon. Confined threads, foreign or remote
workspaces, missing metadata and mixed-provider history are refused.

The complete history is intentionally conservative: metadata establishes
provider participation, not which provider wrote individual hunks. A newer
session does not erase earlier participation. Model names, prompts, PR text
and GitHub account names cannot override this result. A source fingerprint
is private local change detection, not a public attestation.

Public provenance may identify the source kind, implementing adapter and
public repository/PR/head. It must not expose instance paths, thread/session/
scope/person identifiers, prompts, private repository records or raw database
errors. Existing authority/privacy review is separate from ordinary review.

## Required completion boundary

A source reader or label command alone does not establish automatic coverage:
workers can currently bypass it through direct GitHub tools. Reliable routing
needs an adopted owner-side entry point for ready/final-head re-request, or a
real runtime integration. The entry point must verify the owned repository,
workspace, branch and exact PR head, retain unrelated labels, handle duplicate
requests and uncertain writes, and reject stale source/head evidence.

GitHub labels are not SHA-bound. A successful label update alone must never be
reported as final-head review evidence. Unknown or mixed provenance retains
existing review coverage and needs an explicit ownership resolution; it does
not silently become a verified default author.

No deployment, runtime/configuration/credential change or connector setting
change is part of this source-reader increment. #1248 is not complete until
the chosen full integration and its acceptance evidence are present.
