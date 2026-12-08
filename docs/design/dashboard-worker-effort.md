# Scoped ordinary-worker effort preference

Issue #1175 inventories three authorities before adding an operation:

| Preference | Authoritative source/consumer | Work boundary |
|---|---|---|
| Ordinary worker defaults | instance global/adapter/scope defaults, `Core.ModelOf`, then recorded session fields | This slice: effort only |
| Supervisor policy | scope supervisor configuration, supervisor Sessions/Budget/LoopGuard and chat answer policy | Child #1229; #1196 and context/home owners retain their changes |
| Agent/model/provider configuration | adapter factories and launch validation; existing sessions record actual agent/model | Child #1230; desktop #166 and machine-view #1108 retain ownership |

The optional in-process `control.WorkerEffortPreferences` capability exposes
`GET /api/settings/worker-effort?scope=KEY` and a POST accepting exactly `scope`,
`version`, `effort`. Reads require OpRead; writes reuse the existing owner
dashboard action OpTrust. Every request checks current owner, caller scope,
operation grants, dashboard binding, empty chat identity and non-proposal,
text-readable authority. Member and native transport allowlists exclude it.
Normal authenticated Host/Origin and recent web-action checks remain required.

The read returns configured/effective effort, selected default agent, saved
override and non-bearer version. The configured value retains ModelOf's current
precedence. A saved override affects only a future ordinary Start using that
scope's default agent and omitting an explicit effort. Explicit effort, a different
agent, supervisor/confined launches and existing/resumed sessions keep their
existing behavior. An approved proposal retains its stored effort, including an
empty value; approval never resolves a newly saved preference. Accepted Start
keys return their existing thread before consulting the preference store. No
agent/model/provider, autonomy, budget, admission or worker
state is changed by reading or saving the preference. Saving changes the default
that a later explicit ordinary Start resolves; it never initiates a Start itself.

Values are low/medium/high/xhigh/max, or empty to inherit. Compare, save, revision
increment and exact read-back are one transaction. The version binds scope,
configured client, instance owner, default agent/model and inherited effort;
source changes invalidate the override. Every save advances revision, including
same-value saves and clearing. Invalid input is 400; unauthorized requests 403;
stale versions 409; unsupported API 501; storage failures 500 without storage
details. This configures the existing meaning of Start's omitted effort (the
scope's default); no socket field/message/event is added or reinterpreted.

Settings does not write on opening or selecting a category/channel. An explicit
authorized read opens the editor; Save requires POST success and a fresh GET
matching the committed version, agent and effective value. Uncertain/refused or
changed results remove the editor until a fresh read. No raw configuration or
provider interface is exposed. All local runtime evidence uses synthetic fixtures.

## Recorded source generations

The accepted option (a) from the #1174 maintainer decision also applies here.
`ObserveWorkerEffort` runs explicitly after configuration assembly, before requests
and recovery. In-process embedders must use the same startup order to enable preferences; requests
cannot initialize or retry a failed observer. Legacy embedders without observation
keep ordinary configured-default Start behavior, including scopes absent from
the observer inventory, while preference read/save stays
unavailable. A failed or superseded initialized observer still refuses preference
resolution; the fallback never silently acquires source authority. A separate source journal binds
scope existence, configured client, current owner, default agent/model and
inherited effort. Successfully observed changes rotate a random generation;
removed scopes retain tombstones. A later return to a recorded source cannot
revive an earlier override or CAS token, including when no value existed then.
Healthy unchanged-source restarts preserve the saved override/version.

Observation is optional and bounded to one second. A failed source write disables
this Core's preference operations but does not stop ordinary recorded-work
recovery. If intermediate B left no record, returning A may expose its old saved
effort AND version; that is the accepted availability tradeoff. No startup-fatal
witness or per-restart expiry is introduced. A failed older Core never retries
observation through requests, and an initialized superseded Core cannot reclaim a
new generation. Existing/resumed sessions, proposal replay and accepted keys keep
their recorded choices; this change adds no recovery dependency.

A defensive post-start source transition commits independently of the value
transaction and request cancellation. Every read/save compares its frozen observed
fingerprint/generation to the live source inside its value transaction. It
acquires that observation before the transaction: no source-observer mutex is
acquired from a value transaction. A failed/invalid/canceled save cannot roll back
recorded source history. Value-table errors cannot erase the independent journal.
The initial effort table and separate source table are appended after all actual
main migrations, leaving main's migration prefix unchanged.

The #1230 model-control bridge remains separate, inactive integration work. Its
existing Read/Write contract uses the caller's reader/transaction, never a nested
transaction or commit, and needs a frozen observation provided before that
transaction. This patch supplies no model operation, trusted target producer,
protocol extension, combined model/effort activation or new authority. The
ordinary-start insertion retains existing authority, explicit/proposal/confined
precedence and accepted-key ordering.

Required final-source independent Codex sol/medium implementation, actual Claude
and DISTINCT authority/privacy receipts precede 405's exact hosted train and
landing gates. Completion requires newest containing-main applicable CI and
native critical steps with exact run SHA/ancestry and issue closure. Local focused
Linux checks, cross-builds and policy skips do not replace that evidence. Operator
rollout remains separate. Serial #1174 -> #1226 -> #1175 -> #1176 -> #1177 stays.

## Marked-start integration after #1012 and #1803

The per-scope accepted-key lock and `started` lookup precede every preference
observation/read. `outsideProposal` retains its own refusal ordering. For a new
key only, the omitted effort is resolved once into the local selection before
normal creation or a proposal. Both the initial marked proposal and the
transaction-time `errOutsideChanged` fallback pass that same local value to
`proposeStart`. Hooks may change the saved default or the caller's mark after
resolution; neither proposal route rereads it. Approval replays the recorded
effort, including empty. The request itself is not rewritten.

The landed main migration prefix, including `conversation_marks` and
`supervisor_quiet_budget_holds`, remains verbatim. Only the two effort migrations
are appended. The upgrade regression checks that ordering and retains existing
chat names and the exact quiet-hours hold policy/deadline. No mark, budget,
confinement, accepted-input or history permission is changed by this composition.
