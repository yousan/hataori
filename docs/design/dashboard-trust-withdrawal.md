# Scoped exact-record trust withdrawal

Issue #1177 adds only the optional in-process control.TrustWithdrawals capability.
The existing public Trusts/Untrust messages and core/trust.go remain unchanged.
No new socket message, operation bit, event or golden format is introduced.

GET /api/settings/trust-withdrawal?scope=KEY&id=N reads one exact dynamic database
record and its non-bearer version. POST accepts exactly scope, id, version and
confirm (the same positive id). Both recheck current owner, caller scope/operation
grants, dashboard binding, empty chat identity, non-proposal and readable text.
Read needs OpRead; write reuses owner OpTrust. Native/member route allowlists
exclude the capability; authenticated Host/Origin and recent action proof remain.

The transaction rereads that exact scope/id and compares a version binding all
visible fields, its database generation, current owner and configured client.
The existing integer primary key can be reused: an additive migration initializes
random generations on historical records and triggers refresh them on insertion
and field updates, including updates that return to old values. Historical visible
records and existing CLI/chat insert/withdraw behavior are retained. Generations
are not exposed by public Trusts. A stale confirmation cannot remove a replacement
record even with identical ID, contents and timestamp.

The immediate transaction compares, deletes exactly one row and checks absence
before returning {scope,id,removed:true}. Invalid/unconfirmed input is 400, denied
access 403, missing/wrong-record-scope 404, stale version 409, unsupported API 501;
storage failure is 500 without details and rolls back removal. No filesystem path
is accepted as a mutation target; no file is opened, removed, reset or changed.
Configured trust_files, protected project settings and existing sessions are not
modified. Only a later launch reads the reduced dynamic trust set. No worker
launch, restart or provider action is performed.

Each listed record has an explicit authorized preparation read. Confirmation
shows the current exact scope, repository, file and ID. POST success alone is
insufficient: its receipt must identify the intended record, and a fresh exact
GET must return 404. A remaining/replaced record, refusal or read-back error hides
the editor and requires a fresh read. Only confirmed absence removes the row from
the list and reports success. Opening the list or preparation changes no trust.

Independent implementation, separate privacy/authority and mandatory Claude
reviews, focused serial synthetic Linux checks, pinned committed build, and full
exact ready-head/macOS/actual-main CI remain required. The existing pinned desktop
composition gate is preserved. Operator rollout is separate.
