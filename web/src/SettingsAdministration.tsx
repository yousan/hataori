import { WorkerEffortSettings } from "./WorkerEffortSettings";
import { ChannelNameSettings } from "./ChannelNameSettings";
import { ConversationLimitSettings } from "./ConversationLimitSettings";
import { trusts } from "./api";
import { SettingsAction } from "./SettingsAction";
import type { AgentLimits, ClientState, Me, ScopeInfo, ThreadInfo } from "./api";
import { t } from "./catalog";
import { when, windowName } from "./format";
import { Trusts } from "./Trusts";
import { SettingsRow } from "./SettingsRow";

export type AdminCategory = "connections" | "agents" | "limits" | "permissions";

// All values are existing caller-filtered observations. This is not an admin
// role check, a configuration reader, or a substitute for server authority.
export function SettingsAdministration(props: {
  category: AdminCategory; clients: ClientState[]; scopes: ScopeInfo[] | null;
  threads: ThreadInfo[] | null; limits: AgentLimits[]; now: number;
  me: Me | null; signedOut: boolean;
}) {
  const { category, clients, scopes, threads, limits, now, me, signedOut } = props;
  const agents = [...new Set((threads ?? []).filter(x => x.agent || x.model).map(x => t("table.agentModel", { agent: x.agent || t("table.none"), model: x.model || t("table.none") })))];
  return <section data-settings-admin={category}>
    <p className="muted">{t("settings.observations")}</p>
    {category === "connections" && <>
      <SettingsRow label={t("settings.chatClients")}><ul>{clients.map(c => <li key={c.client}>{t(c.connected ? "tree.chatUp" : "tree.chatDown", { client: c.client })}</li>)}</ul></SettingsRow>
      <SettingsRow label={t("settings.visibleChannels")}>{scopes === null ? <p className="muted">{t("settings.unavailable")}</p> : <ul>{scopes.map(s => <li key={s.key}>{s.name || s.key}</li>)}</ul>}</SettingsRow>
      {!signedOut && me && scopes && <ChannelNameSettings key={me.person} scopes={scopes} />}
    </>}
    {category === "agents" && <><p className="muted">{t("settings.recordedAgents")}</p><SettingsRow label={t("table.agent")}>{agents.length ? <ul>{agents.map(a => <li key={a}>{a}</li>)}</ul> : <p className="muted">{t("settings.unavailable")}</p>}</SettingsRow></>}
    {category === "agents" && !signedOut && me && scopes && <WorkerEffortSettings key={me.person} scopes={scopes} />}
    {category === "limits" && <>
      <p className="muted">{t("settings.observedLimits")}</p>
      {limits.length ? limits.map(l => <SettingsRow key={l.agent} label={l.agent}><div data-settings-limit={l.agent}>
        {l.windows.map(w => <p key={w.name}>{t("limits.window", { window: windowName(w), used: w.used })}{w.resets && t("limits.resets", { time: when(w.resets) })}</p>)}
        <p className="muted" data-stale={now - Date.parse(l.at) > l.every * 1000}>{t("limits.asOf", { time: when(l.at) })}</p>
      </div></SettingsRow>) : <SettingsRow label={t("limits.label")}><p className="muted">{t("settings.unavailable")}</p></SettingsRow>}
    </>}
    {category === "limits" && !signedOut && me && scopes && <ConversationLimitSettings key={me.person} scopes={scopes} />}
    {category === "permissions" && <>
      <p className="muted">{t("settings.permissionsNote")}</p>
      <SettingsRow label={t("trusts.title")}>{!signedOut && me ? <SettingsAction key={me.person} check={trusts}><Trusts /></SettingsAction> : <p className="muted">{t("settings.unavailable")}</p>}</SettingsRow>
    </>}
    <p className="muted">{t(category === "agents" ? "workerEffort.unsupported" : category === "permissions" ? "trustWithdrawal.noOtherEditor" : category === "connections" ? "channelName.unsupported" : category === "limits" ? "conversationLimit.otherLimits" : "settings.noEditor")}</p>
  </section>;
}
