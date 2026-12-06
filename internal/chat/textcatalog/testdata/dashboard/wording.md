# Dashboard wording pairs

Inspected source: `d27bc14e912b6235038aea1919c30ddace669d7d`. All 90 English/Japanese pairs are listed below.

These are proposed chat assets, not runtime localization. Source mappings and exclusions are in [sources.json](sources.json); byte-exact composed examples are in [examples.json](examples.json).

Parameters ending in `Quoted` are already Go `%q`-formatted strings. Booleans/integers, references, versions, routes, command strings, host labels, links and nested messages are already formatted and are inserted literally once. The caller must select/render nested messages before supplying them; parameters are never recursively localized or evaluated. Status examples retain raw state/route values in both languages and compose translated message paragraphs. The decision example additionally passes a pre-rendered English message unchanged, exercising opacity of nested message values. Label rows are future display assets, never permission or route identifiers.

## Wording

### `dashboard.link.approval_unavailable`

Kind: `text`; parameters: none.

English:
```text
No personal link was issued: current approval or the selected running listener is unavailable. Your request is retained; use request-status, then explicitly resume after the owner/operator checks it.
```
Japanese:
```text
個人用リンクは発行されませんでした。現在の承認、または選択した稼働中の待受が利用できません。申請は保持されています。request-status を使い、所有者または運用担当者の確認後に明示的に再開してください。
```

### `dashboard.link.request_access`

Kind: `text`; parameters: none.

English:
```text
You may not sign in to this dashboard. A named member already allowed in this scope can use this bot's dashboard command with action request to record a private pending request. This does not grant access.
```
Japanese:
```text
このダッシュボードにはサインインできません。このスコープですでに許可されている記名メンバーは、このボットの dashboard コマンドで action に request を指定し、非公開の保留申請を記録できます。これだけではアクセスは許可されません。
```

### `dashboard.link.forbidden`

Kind: `text`; parameters: none.

English:
```text
You may not sign in to this dashboard.
```
Japanese:
```text
このダッシュボードにはサインインできません。
```

### `dashboard.link.dm_failed`

Kind: `text`; parameters: none.

English:
```text
No link: a direct message could not be sent to you.
```
Japanese:
```text
リンクはありません。あなたにダイレクトメッセージを送信できませんでした。
```

### `dashboard.link.no_dashboard`

Kind: `text`; parameters: `help`.

English:
```text
This hataori instance has no dashboard.

{{.help}}
```
Japanese:
```text
この hataori インスタンスにはダッシュボードがありません。

{{.help}}
```

### `dashboard.link.listener_unavailable`

Kind: `text`; parameters: `help`.

English:
```text
No link: the selected dashboard listener is unavailable or could not create a sign-in link.

{{.help}}
```
Japanese:
```text
リンクはありません。選択したダッシュボードの待受が利用できないか、サインインリンクを作成できませんでした。

{{.help}}
```

### `dashboard.link.invalid_url`

Kind: `text`; parameters: `help`.

English:
```text
No link: the dashboard did not return a usable listener URL.

{{.help}}
```
Japanese:
```text
リンクはありません。ダッシュボードから利用可能な待受 URL が返されませんでした。

{{.help}}
```

### `dashboard.access.forbidden`

Kind: `text`; parameters: none.

English:
```text
Only a named person already allowed in the requested scope may inspect their own pending request. A reference grants no permission. No dashboard access was granted.
```
Japanese:
```text
指定したスコープですでに許可されている記名ユーザーだけが、自分の保留申請を確認できます。参照番号は権限を与えません。ダッシュボードへのアクセスは許可されていません。
```

### `dashboard.access.unconfirmed`

Kind: `text`; parameters: none.

English:
```text
Dashboard request status could not be confirmed. Use this bot's request-status action to recover your latest authenticated request; do not forward another person's link.
```
Japanese:
```text
ダッシュボード申請の状態を確認できませんでした。このボットの request-status アクションで、現在認証されている自分の最新申請を復元してください。他の人のリンクを転送しないでください。
```

### `dashboard.access.status`

Kind: `text`; parameters: `reference`, `scopeQuoted`, `route`, `version`, `state`, `approved`, `listenerReady`, `notification`, `outcome`, `attempts`, `message`.

English:
```text
Dashboard access request {{.reference}}
Scope: {{.scopeQuoted}}
Route: {{.route}}
Version: {{.version}}
State: {{.state}}
Approval: {{.approved}}
Selected listener observed ready: {{.listenerReady}}
Owner notification: {{.notification}}
Last delivery outcome: {{.outcome}}
Attempts: {{.attempts}}
{{.message}}
```
Japanese:
```text
ダッシュボード利用申請 {{.reference}}
スコープ: {{.scopeQuoted}}
経路: {{.route}}
バージョン: {{.version}}
状態: {{.state}}
承認: {{.approved}}
選択した待受の稼働確認済み: {{.listenerReady}}
所有者への通知: {{.notification}}
前回の配信結果: {{.outcome}}
試行回数: {{.attempts}}
{{.message}}
```

### `dashboard.access.retry_at`

Kind: `text`; parameters: `retryAt`.

English:
```text

retry_at: {{.retryAt}} (Unix seconds)
```
Japanese:
```text

retry_at: {{.retryAt}} (Unix 秒)
```

### `dashboard.access.command_route`

Kind: `text`; parameters: none.

English:
```text
this bot's dashboard command with action request-status or request-resume
```
Japanese:
```text
このボットの dashboard コマンドで action に request-status または request-resume を指定
```

### `dashboard.access.text_route`

Kind: `text`; parameters: `trigger`.

English:
```text
{{.trigger}} dashboard request-status [reference] or {{.trigger}} dashboard request-resume [reference]
```
Japanese:
```text
{{.trigger}} dashboard request-status [reference] or {{.trigger}} dashboard request-resume [reference]
```

### `dashboard.access.resume_help`

Kind: `text`; parameters: `route`.

English:
```text

Use {{.route}}. Without a reference, these recover your latest request in the current authenticated scope. Status sends no owner notice; resume can retry only a confirmed non-delivery within finite limits.
```
Japanese:
```text

{{.route}} を使用してください。参照番号を省略すると、現在認証されているスコープで自分の最新申請を復元します。status は所有者に通知しません。resume は未配信と確認できた場合だけ、有限の制限内で再試行できます。
```

### `dashboard.access.recovery`

Kind: `text`; parameters: none.

English:
```text
request-status or request-resume
```
Japanese:
```text
request-status or request-resume
```

### `dashboard.access.owner_recovery`

Kind: `text`; parameters: none.

English:
```text
request-review with the exact reference/version you retained privately
```
Japanese:
```text
非公開で保持している正確な reference/version を指定した request-review
```

### `dashboard.access.dm_failed`

Kind: `text`; parameters: `recovery`.

English:
```text
Dashboard response could not be delivered privately. This delivery failure does not confirm the current access decision. Allow direct messages and use this bot's dashboard {{.recovery}} command to check the current private state.
```
Japanese:
```text
ダッシュボードの応答を非公開で配信できませんでした。この配信失敗から現在のアクセス判断は確認できません。ダイレクトメッセージを許可し、このボットの dashboard {{.recovery}} コマンドで現在の非公開の状態を確認してください。
```

### `dashboard.decision.unconfirmed`

Kind: `text`; parameters: none.

English:
```text
The decision could not be confirmed. Only the current owner may privately decide an exact current request/version. Use request-review to inspect it; stale, superseded, denied or revoked actions cannot grant access.
```
Japanese:
```text
判断を確認できませんでした。現在の所有者だけが、正確な現在の request/version を非公開で判断できます。request-review で確認してください。古い、置き換え済み、拒否済み、取り消し済みの操作ではアクセスは許可されません。
```

### `dashboard.decision.status`

Kind: `text`; parameters: `reference`, `version`, `requesterQuoted`, `identityQuoted`, `scopeQuoted`, `route`, `decision`, `message`.

English:
```text
Dashboard request {{.reference}}
Version: {{.version}}
Requester: {{.requesterQuoted}}
Distinct identity: {{.identityQuoted}}
Scope: {{.scopeQuoted}}
Route: {{.route}}
Decision: {{.decision}}
{{.message}}
Use this bot's dashboard request-review, approve, deny or revoke action with the exact reference/version. The requester resumes privately for their own link; never forward yours.
```
Japanese:
```text
ダッシュボード申請 {{.reference}}
バージョン: {{.version}}
申請者: {{.requesterQuoted}}
個別の識別情報: {{.identityQuoted}}
スコープ: {{.scopeQuoted}}
経路: {{.route}}
判断: {{.decision}}
{{.message}}
このボットの dashboard request-review、approve、deny、revoke アクションに正確な reference/version を指定してください。申請者が自分のリンクを非公開で再開します。あなたのリンクを転送しないでください。
```

### `dashboard.setup.help_command`

Kind: `text`; parameters: none.

English:
```text
this bot's dashboard command with action set to help
```
Japanese:
```text
このボットの dashboard コマンドで action に help を指定
```

### `dashboard.setup.again_command`

Kind: `text`; parameters: none.

English:
```text
this bot's dashboard command
```
Japanese:
```text
このボットの dashboard コマンド
```

### `dashboard.setup.text_help`

Kind: `text`; parameters: `trigger`.

English:
```text
{{.trigger}} dashboard help
```
Japanese:
```text
{{.trigger}} dashboard help
```

### `dashboard.setup.text_again`

Kind: `text`; parameters: `trigger`.

English:
```text
{{.trigger}} dashboard
```
Japanese:
```text
{{.trigger}} dashboard
```

### `dashboard.setup.help`

Kind: `text`; parameters: `helpCommand`, `againCommand`, `privateRouteHelp`.

English:
```text
For local-only setup, ask the instance operator to add or merge "dashboard": {"listen": "127.0.0.1:7466"} in this instance's config/hataori.json, preserving any existing dashboard.web settings, then apply the configuration and restart the instance. This request changes no configuration and starts no listener. On the instance host, hataori signin --root <instance-root> checks the local listener; hataori signin --web --root <instance-root> keeps an explicitly configured web selection. For setup help from chat, use {{.helpCommand}}. After setup, use {{.againCommand}} again to check the selected listener and request a personal link. This does not verify access from another device.

{{.privateRouteHelp}}
```
Japanese:
```text
ローカル専用で設定するには、既存の dashboard.web 設定を保持したまま、このインスタンスの config/hataori.json に "dashboard": {"listen": "127.0.0.1:7466"} を追加または統合し、設定を適用してインスタンスを再起動するよう運用担当者に依頼してください。この申請は設定を変更せず、待受も開始しません。インスタンスのホスト上で hataori signin --root <instance-root> を実行するとローカルの待受を確認できます。hataori signin --web --root <instance-root> は明示的に選択した web の設定を維持します。チャットで設定の案内を得るには {{.helpCommand}} を使用してください。設定後は {{.againCommand}} をもう一度使用して選択した待受を確認し、個人用リンクを申請してください。これだけでは別の端末からのアクセスを検証できません。

{{.privateRouteHelp}}
```

### `dashboard.route.help`

Kind: `text`; parameters: none.

English:
```text
This instance machine: open an instance localhost URL on the machine running hataori. localhost refers to the device where the browser runs.
Another computer: with hataori and SSH available, run hataori connect <instance-ssh-host> --root <instance-root> there, using the root path on the instance machine, or ask the operator about SSH forwarding. An SSH-forwarded localhost URL works on the client computer running the SSH forward; keep that connection open. It is not a phone URL.
Phone: ask the operator about a private VPN or an internal HTTPS dashboard address configured for this instance and reachable from the phone. This does not require phone SSH or a particular VPN product.
This help does not verify remote reachability, grant access or configure a route; it starts no listener or proxy. Keep the route private. Never forward someone else's personal sign-in link.
```
Japanese:
```text
このインスタンスのマシン: hataori が動いているマシンでインスタンスの localhost URL を開いてください。localhost はブラウザーが動いている端末自身を指します。
別のコンピューター: その端末で hataori と SSH が利用できる場合、インスタンス側のルートパスを指定して hataori connect <instance-ssh-host> --root <instance-root> を実行するか、運用担当者に SSH 転送を相談してください。SSH 転送された localhost URL は転送を実行しているクライアントのコンピューターで利用できます。接続を開いたままにしてください。電話用の URL ではありません。
電話: このインスタンス用に設定され、電話から到達可能なプライベート VPN または内部 HTTPS ダッシュボードのアドレスを運用担当者に確認してください。電話上の SSH や特定の VPN 製品は必須ではありません。
この案内はリモート到達性を検証せず、アクセス権を付与せず、経路も設定しません。待受やプロキシを開始しません。経路を非公開に保ち、他の人の個人用サインインリンクを転送しないでください。
```

### `dashboard.help.dm_failed`

Kind: `text`; parameters: none.

English:
```text
Dashboard help could not be delivered privately. Allow direct messages and try the dashboard command again.
```
Japanese:
```text
ダッシュボードの案内を非公開で配信できませんでした。ダイレクトメッセージを許可し、dashboard コマンドをもう一度実行してください。
```

### `dashboard.link.intro`

Kind: `text`; parameters: none.

English:
```text
Your personal dashboard sign-in link. It works once, and only for a short while.

```
Japanese:
```text
あなた専用のダッシュボードのサインインリンクです。短時間だけ有効で、一度だけ利用できます。

```

### `dashboard.link.unknown_host`

Kind: `text`; parameters: none.

English:
```text
The instance host name is unavailable. Open this URL on the machine running this hataori instance. 
```
Japanese:
```text
インスタンスのホスト名を取得できません。この hataori インスタンスが動いているマシンで URL を開いてください。 
```

### `dashboard.link.instance_host`

Kind: `text`; parameters: `host`.

English:
```text
Open this URL on the instance host {{.host}}, where this hataori instance is running. 
```
Japanese:
```text
この hataori インスタンスが動いているホスト {{.host}} 上で URL を開いてください。 
```

### `dashboard.link.local_device`

Kind: `text`; parameters: none.

English:
```text
localhost on another computer or phone refers to that device, not this instance.

```
Japanese:
```text
別のコンピューターや電話の localhost は、その端末自身を指し、このインスタンスではありません。

```

### `dashboard.link.web`

Kind: `text`; parameters: none.

English:
```text
This keeps the selected web listener. Its remote reachability is not verified by this command.

```
Japanese:
```text
選択した web の待受を維持します。このコマンドではリモートからの到達性は検証されません。

```

### `dashboard.link.compose`

Kind: `text`; parameters: `guidance`, `link`.

English:
```text
{{.guidance}}{{.link}}
```
Japanese:
```text
{{.guidance}}{{.link}}
```

### `dashboard.setup.forbidden`

Kind: `text`; parameters: none.

English:
```text
Only the current owner may inspect or apply local dashboard setup.
```
Japanese:
```text
現在の所有者だけが、ローカルのダッシュボード設定を確認・適用できます。
```

### `dashboard.setup.failed`

Kind: `text`; parameters: `help`.

English:
```text
Dashboard setup was not applied: the request may be stale, cancelled, invalid or unavailable. Use this bot's dashboard status action to resume your latest private request, or plan a fresh loopback-only change.

{{.help}}
```
Japanese:
```text
ダッシュボード設定は適用されませんでした。申請が古い、キャンセル済み、無効、または利用できない可能性があります。このボットの dashboard status アクションで自分の最新の非公開申請を再開するか、新しいループバック専用の変更を計画してください。

{{.help}}
```

### `dashboard.setup.changed`

Kind: `text`; parameters: none.

English:
```text
The selected local listener or current access changed. Resume again after the operator checks it.
```
Japanese:
```text
選択したローカルの待受または現在のアクセス権が変わりました。運用担当者の確認後にもう一度再開してください。
```

### `dashboard.setup.status`

Kind: `text`; parameters: `reference`, `state`, `listen`, `version`, `message`.

English:
```text
Local dashboard setup {{.reference}}
State: {{.state}}
Listen: {{.listen}}
Version: {{.version}}
{{.message}}
```
Japanese:
```text
ローカルのダッシュボード設定 {{.reference}}
状態: {{.state}}
待受: {{.listen}}
バージョン: {{.version}}
{{.message}}
```

### `dashboard.setup.command_route`

Kind: `text`; parameters: none.

English:
```text
this bot's dashboard command with action, reference and version options
```
Japanese:
```text
このボットの dashboard コマンドで action、reference、version オプションを指定
```

### `dashboard.setup.text_route`

Kind: `text`; parameters: `trigger`.

English:
```text
{{.trigger}} dashboard <action> [reference] [version]
```
Japanese:
```text
{{.trigger}} dashboard <action> [reference] [version]
```

### `dashboard.setup.actions`

Kind: `text`; parameters: `route`.

English:
```text

Actions: help, plan, apply, status, resume, cancel. Use {{.route}}. Status/resume without a reference finds your latest request. Local CLI: hataori dashboard-setup --root <instance-root> <action> [reference] [version].
```
Japanese:
```text

アクション: help, plan, apply, status, resume, cancel。{{.route}} を使用してください。参照番号なしの status/resume は自分の最新申請を検索します。ローカル CLI: hataori dashboard-setup --root <instance-root> <action> [reference] [version]。
```

### `dashboard.access.queue_full`

Kind: `text`; parameters: none.

English:
```text
Pending request capacity is full. This request was not recorded; retry later. Access has not been granted.
```
Japanese:
```text
保留申請の上限に達しています。この申請は記録されませんでした。後で再試行してください。アクセスは許可されていません。
```

### `dashboard.access.recorded`

Kind: `text`; parameters: none.

English:
```text
Request recorded only. Dashboard sign-in requires the current owner's explicit decision; notification alone grants nothing. Use request-status or request-resume with this bot. Edited commands keep their first intent; send a new request to change it.
```
Japanese:
```text
申請の記録だけが完了しました。ダッシュボードへのサインインには現在の所有者による明示的な判断が必要で、通知だけでは何も許可されません。このボットで request-status または request-resume を使用してください。編集されたコマンドは最初の意図を保持します。意図を変更するには新しく申請してください。
```

### `dashboard.access.superseded`

Kind: `text`; parameters: none.

English:
```text
This request version was superseded by a changed intent. No permission was granted.
```
Japanese:
```text
この申請バージョンは意図の変更によって置き換えられました。権限は付与されていません。
```

### `dashboard.access.authorization_changed`

Kind: `text`; parameters: none.

English:
```text
Current authorization changed. This approval is no longer usable; no link was issued.
```
Japanese:
```text
現在の権限が変わりました。この承認はもう利用できず、リンクは発行されませんでした。
```

### `dashboard.access.approved`

Kind: `text`; parameters: none.

English:
```text
Approved for this distinct identity and scope only. Resume explicitly for a newly revalidated personal link.
```
Japanese:
```text
この個別の識別情報とスコープに対してだけ承認されています。再検証された新しい個人用リンクを得るには、明示的に再開してください。
```

### `dashboard.access.listener_not_ready`

Kind: `text`; parameters: none.

English:
```text
 The selected listener is not observed serving. Ask the operator to check it, then resume this same request.
```
Japanese:
```text
 選択した待受の稼働は確認できていません。運用担当者に確認を依頼し、この同じ申請を再開してください。
```

### `dashboard.access.configuration_changed`

Kind: `text`; parameters: none.

English:
```text
Current configuration or authorization changed. Send a fresh request; this old version cannot notify or grant access.
```
Japanese:
```text
現在の設定または権限が変わりました。新しく申請してください。この古いバージョンでは通知もアクセス許可もできません。
```

### `dashboard.access.intent_changed`

Kind: `text`; parameters: none.

English:
```text
Authorization changed after this intent. It remains recorded, but cannot notify or grant access; submit a fresh request.
```
Japanese:
```text
この意図の記録後に権限が変わりました。記録は保持されていますが、通知もアクセス許可もできません。新しく申請してください。
```

### `dashboard.access.deferred`

Kind: `text`; parameters: none.

English:
```text
 Owner notification is deferred; resume at or after retry_at. Status alone sends nothing.
```
Japanese:
```text
 所有者への通知は延期されています。retry_at 以降に再開してください。status だけでは何も送信されません。
```

### `dashboard.access.delivery_unknown`

Kind: `text`; parameters: none.

English:
```text
 Owner delivery is unconfirmed. It is not automatically repeated after restart or ambiguous failure; an operator must check delivery. The pending request is retained.
```
Japanese:
```text
 所有者への配信は未確認です。再起動や結果不明の失敗後に自動で繰り返されません。運用担当者が配信を確認する必要があります。保留申請は保持されています。
```

### `dashboard.access.retry_exhausted`

Kind: `text`; parameters: none.

English:
```text
 Owner notification retry limit reached. Delivery is not confirmed; the pending request is retained.
```
Japanese:
```text
 所有者への通知の再試行上限に達しました。配信は未確認です。保留申請は保持されています。
```

### `dashboard.access.terminal`

Kind: `text`; parameters: `decision`.

English:
```text
This request is {{.decision}}. It cannot send another owner notice or reuse a denied/revoked approval.
```
Japanese:
```text
この申請は {{.decision}} です。所有者への追加通知や、拒否済み・取り消し済みの承認の再利用はできません。
```

### `dashboard.decision.durable`

Kind: `text`; parameters: none.

English:
```text
This exact request's decision is durable. Approval adds no scope or owner capability and does not prove listener readiness. The requester must resume privately for a revalidated personal link.
```
Japanese:
```text
この正確な申請に対する判断は永続化されています。承認はスコープや所有者の権限を追加せず、待受の稼働も証明しません。申請者が非公開で再開し、再検証された個人用リンクを取得する必要があります。
```

### `dashboard.setup.plan_help`

Kind: `text`; parameters: none.

English:
```text
Plan local-only dashboard setup, inspect its reference and version, then explicitly apply that exact version. Apply saves an exact-source-version loopback setting in instance state; it does not edit config/hataori.json or start a listener. Ask the operator to restart, then resume the same reference. Alternatively merge the proposed loopback listen value into config/hataori.json, preserving all other settings, restart and resume. Any source-file edit invalidates a state-based override. No dashboard or settings page is needed.
```
Japanese:
```text
ローカル専用のダッシュボード設定を計画し、参照番号とバージョンを確認して、その正確なバージョンを明示的に適用してください。apply は正確なソースバージョンに結び付けたループバック設定をインスタンスの状態に保存します。config/hataori.json の編集や待受の開始はしません。運用担当者に再起動を依頼し、同じ参照番号で再開してください。別の方法として、他のすべての設定を保持したまま提案されたループバックの listen 値を config/hataori.json に統合し、再起動して再開できます。ソースファイルの編集は状態ベースの上書きを無効にします。ダッシュボードや設定ページは必要ありません。
```

### `dashboard.setup.requested`

Kind: `text`; parameters: none.

English:
```text
Inspect this loopback-only plan, then apply its exact reference/version. Or add the same listen value to config/hataori.json without changing other settings, restart and resume this reference.
```
Japanese:
```text
このループバック専用の計画を確認し、正確な reference/version を適用してください。または他の設定を変えずに同じ listen 値を config/hataori.json に追加し、再起動してこの参照番号で再開してください。
```

### `dashboard.setup.cancelled`

Kind: `text`; parameters: none.

English:
```text
Continuation cancelled. Any already applied setting is retained; cancellation does not undo configuration.
```
Japanese:
```text
継続をキャンセルしました。すでに適用された設定は保持されます。キャンセルしても設定は元に戻りません。
```

### `dashboard.setup.conflict`

Kind: `text`; parameters: none.

English:
```text
Source configuration changed. Nothing is overwritten; inspect a fresh plan.
```
Japanese:
```text
元の設定が変わりました。何も上書きされません。新しい計画を確認してください。
```

### `dashboard.setup.restart_required`

Kind: `text`; parameters: none.

English:
```text
The local setting is applied or present in config. Ask the operator to restart, then resume; no running listener has been verified. Source-file edits invalidate state-based settings.
```
Japanese:
```text
ローカル設定は適用済み、または設定ファイルに存在します。運用担当者に再起動を依頼してから再開してください。稼働中の待受はまだ検証されていません。ソースファイルの編集は状態ベースの設定を無効にします。
```

### `dashboard.setup.ready`

Kind: `text`; parameters: none.

English:
```text
The selected running loopback listener was observed. Resume can now request your personal sign-in link after another access/listener check.
```
Japanese:
```text
選択した稼働中のループバック待受を確認しました。resume では、アクセス権と待受を再確認した後に個人用サインインリンクを申請できます。
```

### `dashboard.command.description`

Kind: `description`; parameters: none.

English:
```text
Get a dashboard sign-in link in a direct message
```
Japanese:
```text
ダッシュボードのサインインリンクをダイレクトメッセージで取得
```

### `dashboard.command.action_description`

Kind: `description`; parameters: none.

English:
```text
Setup/member request or owner request-review/approve/deny/revoke; omit for a link
```
Japanese:
```text
設定・メンバー申請、所有者の request-review/approve/deny/revoke。リンク取得時は省略
```

### `dashboard.command.reference_description`

Kind: `description`; parameters: none.

English:
```text
Your private pending request or setup reference
```
Japanese:
```text
自分の非公開の保留申請または設定の参照番号
```

### `dashboard.command.version_description`

Kind: `description`; parameters: none.

English:
```text
The exact plan version for apply or cancel
```
Japanese:
```text
apply または cancel の対象となる正確な計画バージョン
```

### `dashboard.command.listen_description`

Kind: `description`; parameters: none.

English:
```text
Explicit loopback address for a local plan
```
Japanese:
```text
ローカル計画の明示的なループバックアドレス
```

### `dashboard.command.scope_description`

Kind: `description`; parameters: none.

English:
```text
Requested scope where you already have permission
```
Japanese:
```text
すでに権限のある申請対象スコープ
```

### `dashboard.command.route_description`

Kind: `description`; parameters: none.

English:
```text
Requested local or web route; grants no access
```
Japanese:
```text
申請する local または web 経路。アクセス権は付与しない
```

### `dashboard.owner.notice`

Kind: `text`; parameters: `requesterQuoted`, `identityQuoted`, `scopeQuoted`, `route`, `reference`, `version`.

English:
```text
Pending dashboard access request
Requester: {{.requesterQuoted}}
Distinct surface identity: {{.identityQuoted}}
Requested scope: {{.scopeQuoted}}
Route: {{.route}}
Request: {{.reference}}
Version: {{.version}}
Notification only; no permission was granted. Review this exact reference/version privately with request-review, then approve or deny; use revoke to withdraw approval.
```
Japanese:
```text
保留中のダッシュボード利用申請
申請者: {{.requesterQuoted}}
個別のチャット識別情報: {{.identityQuoted}}
申請スコープ: {{.scopeQuoted}}
経路: {{.route}}
申請: {{.reference}}
バージョン: {{.version}}
通知のみで、権限は付与されていません。この正確な reference/version を request-review で非公開に確認し、approve または deny を実行してください。承認を取り消すには revoke を使用してください。
```

### `dashboard.state.pending`

Kind: `text`; parameters: none.

English:
```text
pending
```
Japanese:
```text
保留中
```

### `dashboard.state.approved`

Kind: `text`; parameters: none.

English:
```text
approved
```
Japanese:
```text
承認済み
```

### `dashboard.state.denied`

Kind: `text`; parameters: none.

English:
```text
denied
```
Japanese:
```text
拒否済み
```

### `dashboard.state.revoked`

Kind: `text`; parameters: none.

English:
```text
revoked
```
Japanese:
```text
取り消し済み
```

### `dashboard.state.superseded`

Kind: `text`; parameters: none.

English:
```text
superseded
```
Japanese:
```text
置き換え済み
```

### `dashboard.state.authorization_changed`

Kind: `text`; parameters: none.

English:
```text
authorization_changed
```
Japanese:
```text
権限変更あり
```

### `dashboard.state.not_recorded`

Kind: `text`; parameters: none.

English:
```text
not_recorded
```
Japanese:
```text
未記録
```

### `dashboard.state.instructions_shown`

Kind: `text`; parameters: none.

English:
```text
instructions_shown
```
Japanese:
```text
案内表示済み
```

### `dashboard.state.requested`

Kind: `text`; parameters: none.

English:
```text
requested
```
Japanese:
```text
申請済み
```

### `dashboard.state.cancelled`

Kind: `text`; parameters: none.

English:
```text
cancelled
```
Japanese:
```text
キャンセル済み
```

### `dashboard.state.conflict`

Kind: `text`; parameters: none.

English:
```text
conflict
```
Japanese:
```text
競合
```

### `dashboard.state.restart_required`

Kind: `text`; parameters: none.

English:
```text
restart_required
```
Japanese:
```text
再起動が必要
```

### `dashboard.state.ready`

Kind: `text`; parameters: none.

English:
```text
ready
```
Japanese:
```text
稼働確認済み
```

### `dashboard.state.not_ready`

Kind: `text`; parameters: none.

English:
```text
not_ready
```
Japanese:
```text
稼働未確認
```

### `dashboard.notification.queue_full`

Kind: `text`; parameters: none.

English:
```text
queue_full
```
Japanese:
```text
受付上限
```

### `dashboard.notification.superseded`

Kind: `text`; parameters: none.

English:
```text
superseded
```
Japanese:
```text
置き換え済み
```

### `dashboard.notification.deferred`

Kind: `text`; parameters: none.

English:
```text
deferred
```
Japanese:
```text
延期中
```

### `dashboard.notification.delivery_unknown`

Kind: `text`; parameters: none.

English:
```text
delivery_unknown
```
Japanese:
```text
配信結果不明
```

### `dashboard.notification.retry_exhausted`

Kind: `text`; parameters: none.

English:
```text
retry_exhausted
```
Japanese:
```text
再試行上限到達
```

### `dashboard.notification.delivered`

Kind: `text`; parameters: none.

English:
```text
delivered
```
Japanese:
```text
配信済み
```

### `dashboard.notification.not_delivered`

Kind: `text`; parameters: none.

English:
```text
not_delivered
```
Japanese:
```text
未配信
```

### `dashboard.notification.owner_unreachable`

Kind: `text`; parameters: none.

English:
```text
owner_unreachable
```
Japanese:
```text
所有者に連絡不可
```

### `dashboard.notification.queued`

Kind: `text`; parameters: none.

English:
```text
queued
```
Japanese:
```text
通知待ち
```

### `dashboard.notification.sending`

Kind: `text`; parameters: none.

English:
```text
sending
```
Japanese:
```text
送信開始済み（結果未確認）
```
