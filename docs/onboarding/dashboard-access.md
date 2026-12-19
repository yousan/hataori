# Dashboard access: request to usable private link

Flow/decomposition for [tracker #1141](https://github.com/yousan/hataori/issues/1141).
Original owner **#149** produced this map and child-issue decomposition only.
[#1142](https://github.com/yousan/hataori/issues/1142) is closed through merged
[PR #1145](https://github.com/yousan/hataori/pull/1145). Its implementation and
landing evidence remain with that PR; this map does not replace them. #1141 stays open.
This map is not a design-only approval prerequisite for a small implementation.

## Baseline and shared operations

Status refreshed on 2026-12-06 against main
`d27bc14e912b6235038aea1919c30ddace669d7d` and the linked issues/PRs. Existing
[listener/sign-in rules](../configuration.md#dashboard)
provide loopback and HTTPS listeners, personal single-use five-minute links,
listener-bound sessions and existing access checks. An absent `dashboard`
section serves no dashboard; an empty section selects loopback. The chat path
requests a link and sends it privately; local setup, member requests and owner
decisions now have merged implementations linked below. The map describes the
target journey, not a claim that all remaining acceptance is complete. #1142
alone owns deferred-command completion.

Reuse existing SSH forwarding / `hataori connect` (#360), web listener checks
(#359) and native owner listener (#1071); do not rebuild them. Desktop first-run
installation (#1072) is separate from chat-driven setup of an existing instance.

Conversation requests, slash commands where supported, local CLI/config fallback
and an already reachable settings page must call the same authorized operations:
status/plan, request, apply/decide/revoke, resume, then private delivery. These are
operation descriptions, not claims that new commands or a settings page exist.
No path requires entering an unavailable dashboard to enable that dashboard.

## State and transition map

```mermaid
flowchart TD
    R[Request in chat or command] --> V[Identify requester, scope and current authority]
    V -->|owner or explicitly approved member| L[Inspect listener and device choice]
    V -->|unapproved member| P[Persist access request; private requester status]
    P --> N[Private owner notice; bounded deduplicated retries]
    N -->|approve exact identity and scope| L
    N -->|deny or revoke| X[Private outcome; no usable link or session]
    N -->|unreachable or failed| P
    L -->|local listener ready, same machine| D[Revalidate access and listener; issue personal link privately]
    L -->|missing or incorrect listener| S[Persist setup plan; explicit owner action]
    L -->|another computer or phone| Q[Explicit private remote choice and owner plan]
    Q --> S
    S -->|applied and verified ready| L
    S -->|not applied, failed or restart| U[Resume pending status from chat]
    U --> V
    D -->|delivered| F[Finish transient response through 1142]
    D -->|DM failed, expired or already used| E[Useful private explanation; explicit resume]
    E --> V
```

No transition from “request received”, “help shown”, “plan accepted” or “owner
notified” grants access or proves a listener ready. Denial, revocation and stale
actions cannot be reversed by a duplicate delivery or an old approval button.

| Condition | What the requester sees privately / who acts next |
|---|---|
| Owner, local listener ready | A personal local URL **with the actual instance host label**, saying to open it on that machine. Owner opens it there or chooses a private remote path. Unknown host/readiness must be explained, never invented. |
| No dashboard/listener | Exact missing prerequisite; useful installation help if needed; a chat-accessible local setup plan and status/resume action; config-file fallback. Owner explicitly applies changes, then readiness is checked. No fabricated working URL or settings-page dead end. |
| Non-owner | Pending/denied/approved status for that request only. Owner privately sees distinct surface identity, requested scope and decision controls. No owner link is forwarded; no identity merge or automatic grant. |
| Owner unavailable / notification fails | “Not delivered” or “waiting” accurately, with a durable request reference, retry/status route and bounded notification retry. Rate limiting retains legitimate pending requests. |
| Another computer | Offer existing SSH forwarding first, or an explicitly selected private VPN/internal HTTPS route. A forwarded loopback URL belongs to the **client** machine and is labeled accordingly. |
| Phone | Explain that the instance's loopback URL points at the phone if opened there. Offer a configured private VPN/Tailscale or internal HTTPS route; SSH only where that device actually supports it. No public sharing/Funnel fallback. |
| Applied setup / approved request | Resume the same pending request, re-read current identity, scope, grant, listener and route, then send a short-lived personal link privately. Approval alone never proves connectivity. |
| DM rejected / link expired or consumed | Private actionable failure/status; no credential in a channel. An explicit new attempt revalidates before minting a replacement. Transport/cleanup retries do not mint or resend. |

### Japanese copy examples

All braces below are placeholders, never real hostnames, identities or links.
Actual host labels and links appear only in authorized private delivery.

- Local owner: 「このリンクは、hataoriが動いている **{instance-host}** 上で開いてください。別のPCやスマートフォンの `localhost` では開けません。別の端末で使う場合は、接続方法を選んでください。」
- Unconfigured: 「ダッシュボードの待受が未設定です。まずこのマシンだけで使う設定を案内できます。設定内容を確認して適用するのは所有者です。チャットから設定案・進捗を確認でき、設定ファイルで行う手順も選べます。まだ開けるURLはありません。」
- Pending member: 「このアカウントにはまだ利用許可がありません。申請 {request-ref} を保存しました。所有者への通知は {送信済み／再試行待ち} です。状態確認から再開できます。承認前にリンクは発行されません。」
- Owner notice: 「{surface} の {distinct-requester} が {requested-scope} のダッシュボード利用を申請しました。申請 {request-ref} を確認し、許可または拒否してください。許可しても所有者権限は付与されません。」
- Remote: 「スマートフォンの `localhost` はスマートフォン自身です。接続済みのプライベートVPN、または所有者が設定した内部HTTPS接続を選んでください。公開共有は自動で有効にしません。」
- Not ready / rejected DM: 「申請 {request-ref} は保存されていますが、{待受の確認／DMの許可} が必要です。リンクは公開しません。準備後に状態確認から再開してください。」

## Persistence, authority and error invariants

- A durable pending record binds instance, distinct surface identity, requested
  scope, requested route, state/version and notification outcome. Store neither
  a sign-in link nor an interaction token in it. A resume reference is a lookup
  key, not a bearer permission; a different person cannot use it to inspect or
  decide the request. Restarts do not forget pending setup or approval.
- Repeated/edited requests are idempotent for the same intent; changed scope or
  route requires fresh validation and invalidates stale decisions. Deduplicate
  owner notices by request/version; use bounded per-requester and owner/global
  rate limits, explicit queued state and retry/status, not silent loss or storms.
- Only the owner may apply an instance setup plan or approve/deny/revoke a named
  member. Recheck the owner and request version at decision time. A sign-in grant
  adds no scope membership or owner-only host/native/control/terminal authority.
  Revocation invalidates pending links and existing sessions under current policy.
- Owner-only sign-in remains the default. Recheck current permissions, scope and
  listener immediately before issue and exchange; retain single-use, short
  lifetime and listener/person binding. No sharing an owner's link or credentials.
- Requester-private status, owner-private notices and public messages are separate.
  No signed URLs, tokens, unrelated scopes or secret-bearing errors enter public
  channels, logs or issues. If a surface has neither private reply nor working DM,
  retain status for authenticated resume/CLI and use only a generic public hint.
- Setup distinguishes help, proposed changes, explicit application and observed
  readiness. Do not automatically bind a new port, start a proxy, choose a public
  domain, buy services or alter unrelated configuration. Preserve existing installs;
  stale/conflicting plans refuse safely. Any required operator restart is a stated
  step, never something a planning response silently performs.
- Remote completion checks the selected running listener, URL, Host/Origin and
  TLS/proxy policy. Do not weaken these checks to make a URL work. Public exposure
  requires a separate explicit owner decision outside these children.

## Small implementation children and order

Status snapshot: 2026-12-06. Closed issues below are completed predecessors;
open issues retain their own remaining acceptance even where implementation PRs
have merged.

| Step | Child | Status / implementation | Binary outcome / dependencies |
|---|---|---|---|
| Existing | [#1142](https://github.com/yousan/hataori/issues/1142) | Closed; [PR #1145](https://github.com/yousan/hataori/pull/1145) merged | Private response ends on success/failure without duplicate links or DMs. Retain its landing evidence; do not duplicate cleanup. |
| A | [#1146](https://github.com/yousan/hataori/issues/1146) | Closed; [PR #1158](https://github.com/yousan/hataori/pull/1158) merged | Ready local owner gets a correctly labeled usable private link; missing setup gets a concrete next step. Depends on #1142. **Minimum first usable implementation child, completed.** |
| B | [#1147](https://github.com/yousan/hataori/issues/1147) | Closed; [PR #1159](https://github.com/yousan/hataori/pull/1159) merged | Owner can request a local setup plan, explicitly apply or follow config fallback, verify and resume from chat. Depends on A; establishes pending setup operations reused below. |
| C | [#1148](https://github.com/yousan/hataori/issues/1148) | Closed; [PR #1162](https://github.com/yousan/hataori/pull/1162) merged | Durable member request, accurate private status and bounded private owner notification; never grants access. Depends on B. |
| D | [#1149](https://github.com/yousan/hataori/issues/1149) | Open; [PR #1163](https://github.com/yousan/hataori/pull/1163) merged, remaining acceptance stays in the issue | Owner privately approves/denies/revokes the exact request; current scoped access governs personal links and sessions. Depends on C. C+D form the first usable member-access milestone. |
| E | [#1150](https://github.com/yousan/hataori/issues/1150) | Open; bounded follow-on cuts are linked in the issue | Explicit private remote choice reaches a verified listener and resumes the same request. Depends on B and D for complete owner/member coverage; reuses #360/#359. |

The five children separate read-only routing, setup mutation, notification
delivery, access authority and remote endpoint validation. Fewer would couple
different authority/test boundaries; no extra wizard, generic identity merge,
replacement SSH transport or duplicate #1142 issue is needed. Original order:
**#1142 → A → B → C → D → E**; **D and E remain open**. Re-read those issues and
their linked cuts/PRs before claiming remaining work and clear any exact current
shared-hunk ownership. This map starts no implementation work, requires no
completed child to be reopened, and is not a documentation approval gate or
blocked on the remaining implementation children.

Every implementation child needs focused fixture tests and negative controls
that fail without the fix; captured service payloads where applicable; independent
implementation and separate authority review on the final head; applicable ready
Linux/macOS/tmux CI and actual merge-main CI under existing policy. Preserve any
additional existing gates. No real-account, production, credential, network or
deployment operation is authorized here. Such rollout evidence stays separate.
Deployment instruction delivery/order templates are unchanged; this work does
not claim that operator instructions are injected automatically.
