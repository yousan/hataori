import { useState } from "react";
import type { AgentLimits, ClientState, Me, ScopeInfo, ThreadInfo } from "./api";
import { lang, t } from "./catalog";
import type { Layout } from "./layout";
import type { Density } from "./Tree";
import type { Theme } from "./theme";

import { SettingsAccount } from "./SettingsAccount";
import { SettingsAdministration, type AdminCategory } from "./SettingsAdministration";
import { preferenceResult } from "./preferenceResult";
import "./dashboardSettings.css";

type Category = "personal" | "layout" | "account" | AdminCategory;
const personal = ["personal", "layout", "account"] as const;
const administration = ["connections", "agents", "limits", "permissions"] as const;
export function DashboardSettings(props: {
  me: Me | null; signedOut: boolean; clients: ClientState[]; scopes: ScopeInfo[] | null;
  threads: ThreadInfo[] | null; limits: AgentLimits[]; now: number;
  theme: Theme;
  onTheme: (theme: Theme) => void;
  density: Density;
  onDensity: (density: Density) => void;
  layout: Layout;
  onLayout: (layout: Layout) => void;
}) {
  const [category, setCategory] = useState<Category>("personal");
  const [result, setResult] = useState<"kept" | "pageOnly" | null>(null);
  const pick = (apply: () => void, key: string, expected: string) => { apply(); setResult(preferenceResult(key, expected)); };
  const languageURL = (choice: "en" | "ja") => { const url = new URL(location.href); url.searchParams.set("lang", choice); url.hash = ""; return url.pathname + url.search; };
  return <main className="dashboard-settings">
    <nav className="settings-categories" aria-label={t("nav.settingsCategories")}>
      <h1>{t("nav.settings")}</h1>
      <h2>{t("settings.personalGroup")}</h2>
      {personal.map(c => <button key={c} type="button" data-settings-category={c} aria-pressed={category === c} onClick={() => { setCategory(c); setResult(null); }}>{t(c === "personal" ? "nav.personal" : c === "layout" ? "nav.layout" : "settings.account")}</button>)}
      <h2>{t("settings.adminGroup")}</h2>
      {administration.map(c => <button key={c} type="button" data-settings-category={c} aria-pressed={category === c} onClick={() => { setCategory(c); setResult(null); }}>{t(`settings.${c}`)}</button>)}
    </nav>
    <div className="settings-form">
      {category === "personal" ? <fieldset>
        <legend>{t("nav.personal")}</legend>
        <label>{t("nav.theme")}<select data-setting="theme" value={props.theme} onChange={(e) => pick(() => props.onTheme(e.target.value as Theme), "hataori.theme", e.target.value)}><option value="light">{t("theme.light")}</option><option value="dark">{t("theme.dark")}</option></select></label>
        <label>{t("tree.density")}<select data-setting="density" value={props.density} onChange={(e) => pick(() => props.onDensity(e.target.value as Density), "hataori.density", e.target.value)}><option value="dense">{t("tree.dense")}</option><option value="normal">{t("tree.normal")}</option></select></label>
        <div className="settings-language"><h2>{t("settings.language")}</h2><p>{t("settings.languageReload")}</p>
          <a href={languageURL("en")} hrefLang="en" aria-current={lang === "en" ? "true" : undefined}>{t("settings.english")}</a>
          <a href={languageURL("ja")} hrefLang="ja" aria-current={lang === "ja" ? "true" : undefined}>{t("settings.japanese")}</a>
        </div>
        <h2>{t("settings.notifications")}</h2><p>{t("settings.noNotifications")}</p>
      </fieldset> : category === "layout" ? <fieldset>
        <legend>{t("nav.layout")}</legend>
        <label><input type="checkbox" data-setting="tree" checked={props.layout.tree} onChange={(e) => pick(() => props.onLayout({ ...props.layout, tree: e.target.checked }), "hataori.layout", JSON.stringify({ ...props.layout, tree: e.target.checked }))} />{t("nav.channelPane")}</label>
        <label><input type="checkbox" data-setting="details" checked={props.layout.details} onChange={(e) => pick(() => props.onLayout({ ...props.layout, details: e.target.checked }), "hataori.layout", JSON.stringify({ ...props.layout, details: e.target.checked }))} />{t("nav.detailsPane")}</label>
      </fieldset> : category === "account" ? <SettingsAccount me={props.me} signedOut={props.signedOut} /> : <SettingsAdministration {...props} category={category} />}
      {result && <p role="status" data-preference-result={result}>{t(result === "kept" ? "settings.kept" : "settings.pageOnly")}</p>}
    </div>
  </main>;
}
