# Existing dashboard settings boundaries

Inventory before #1170 implementation, against main c6f9d64b and current
#1108/f28fe9fa, #1133/fcfd034b, #1013/287e555c, #1054/58930a73.

| Category | Supported today | Boundary / missing capability |
| --- | --- | --- |
| Personal appearance/layout | Existing `useTheme`, density and `useLayout` browser choices | Apply immediately; storage may fail. No server save. |
| Language | Existing `?lang=en` / `?lang=ja`, saved by catalog initialization | Explicit page reload; finish unsent work first. |
| Notifications | No dashboard preference or delivery API | Explain unavailable; no switch or permission prompt. |
| Account | Existing session-scoped `GET /api/me` | Show actual person/listener/passkey method; unknown stays unknown. |
| Passkeys | Existing list/remove, web registration and sign-in/proof ceremonies | Own-person keys; current server checks and fresh registration proof remain unchanged. |
| Connections/channels | Existing caller-filtered clients/scopes/layout reads | Read-only observations, not configuration. Editor tracked in #1174. |
| Agents/models/supervisor | Recorded agent/model on readable threads | No defaults/autonomy editor; #1175. Never derive configured defaults from observations. |
| Limits | Existing observed usage windows, report timestamp and interval | Not configured budgets; no editor; #1176. Preserve stale-report label. |
| Permissions/trusted files | Existing scope-filtered trust list, CLI/chat trust management | No dashboard withdrawal operation; #1177. No raw configuration. |
| Access decisions | Existing independently owned DashboardAccess / server decision operation | Remains in its existing global entry point, unchanged. Onboarding #175 owns its behavior. |

#1174–#1177 are unclaimed capability follow-ups, not new workstreams for this
UI owner. They require their own concrete authority contracts and reviews.
No existing server operation, authentication, scope, model, budget, host or
transport source changes in #1170.

Settings checks availability through the existing session-scoped list reads
before offering the existing passkey and trust dialogs once, under account
and administrator categories respectively. It does not duplicate the
onboarding decision UI or infer an administrator role from a browser flag.
Server refusal remains the authority for each supported operation.
