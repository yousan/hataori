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

Full exact ready-head and actual-main CI, independent implementation and separate
privacy/authority review plus mandatory Claude review remain required. Generated
page integration must coordinate the existing pinned desktop companion proof;
no desktop/proof owner gate is waived. Operator rollout remains separate.
