import { ChannelNameSettings } from "./ChannelNameSettings";
import { ConversationLimitSettings } from "./ConversationLimitSettings";
import { trusts } from "./api";
import { SettingsAction } from "./SettingsAction";
import type { AgentLimits, ClientState, Me, ScopeInfo, ThreadInfo } from "./api";
import { t } from "./catalog";
import { when, windowName } from "./format";
import { Trusts } from "./Trusts";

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
  return <fieldset data-settings-admin={category}>
    <legend>{t(`settings.${category}`)}</legend>
    <p>{t("settings.observations")}</p>
    {category === "connections" && <>
      <ul>{clients.map(c => <li key={c.client}>{t(c.connected ? "tree.chatUp" : "tree.chatDown", { client: c.client })}</li>)}</ul>
      <h2>{t("settings.visibleChannels")}</h2>
      {scopes === null ? <p>{t("settings.unavailable")}</p> : <ul>{scopes.map(s => <li key={s.key}>{s.name || s.key}</li>)}</ul>}
      {!signedOut && me && scopes && <ChannelNameSettings key={me.person} scopes={scopes} />}
    </>}
    {category === "agents" && <><p>{t("settings.recordedAgents")}</p>{agents.length ? <ul>{agents.map(a => <li key={a}>{a}</li>)}</ul> : <p>{t("settings.unavailable")}</p>}</>}
    {category === "limits" && <>
      <p>{t("settings.observedLimits")}</p>
      {limits.length ? <ul>{limits.map(l => <li key={l.agent} data-settings-limit={l.agent}>
        <strong>{l.agent}</strong>
        {l.windows.map(w => <p key={w.name}>{t("limits.window", { window: windowName(w), used: w.used })}{w.resets && t("limits.resets", { time: when(w.resets) })}</p>)}
        <p data-stale={now - Date.parse(l.at) > l.every * 1000}>{t("limits.asOf", { time: when(l.at) })}</p>
      </li>)}</ul> : <p>{t("settings.unavailable")}</p>}
    </>}
    {category === "limits" && !signedOut && me && scopes && <ConversationLimitSettings key={me.person} scopes={scopes} />}
    {category === "permissions" && <>
      <p>{t("settings.permissionsNote")}</p>
      {!signedOut && me && <SettingsAction key={me.person} check={trusts}><Trusts /></SettingsAction>}
    </>}
    <p className="muted">{t(category === "connections" ? "channelName.unsupported" : category === "limits" ? "conversationLimit.otherLimits" : "settings.noEditor")}</p>
  </fieldset>;
}
