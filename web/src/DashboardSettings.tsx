import { useState } from "react";
import type { AgentLimits, ClientState, Me, ScopeInfo, ThreadInfo } from "./api";
import { lang, t } from "./catalog";
import type { Layout } from "./layout";
import type { Density } from "./Tree";
import type { Theme } from "./theme";

import { SettingsAccount } from "./SettingsAccount";
import { SettingsAdministration, type AdminCategory } from "./SettingsAdministration";
import { preferenceResult } from "./preferenceResult";
import { SettingsRow } from "./SettingsRow";
import { SettingsIcon } from "./SettingsIcon";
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
  const categoryName = (c: Category) => t(c === "personal" ? "nav.personal" : c === "layout" ? "nav.layout" : `settings.${c}`);
  return <main className="dashboard-settings">
    <nav className="settings-categories" aria-label={t("nav.settingsCategories")}>
      <h2>{t("settings.personalGroup")}</h2>
      {personal.map(c => <button key={c} type="button" data-settings-category={c} aria-pressed={category === c} onClick={() => { setCategory(c); setResult(null); }}><SettingsIcon category={c} />{categoryName(c)}</button>)}
      <h2>{t("settings.adminGroup")}</h2>
      {administration.map(c => <button key={c} type="button" data-settings-category={c} aria-pressed={category === c} onClick={() => { setCategory(c); setResult(null); }}><SettingsIcon category={c} />{categoryName(c)}</button>)}
    </nav>
    <div className="settings-form">
      <h1>{categoryName(category)}</h1>
      {category === "personal" ? <section>
        <SettingsRow label={<label htmlFor="settings-theme">{t("nav.theme")}</label>}><select id="settings-theme" data-setting="theme" value={props.theme} onChange={(e) => pick(() => props.onTheme(e.target.value as Theme), "hataori.theme", e.target.value)}><option value="light">{t("theme.light")}</option><option value="dark">{t("theme.dark")}</option></select></SettingsRow>
        <SettingsRow label={<label htmlFor="settings-density">{t("tree.density")}</label>}><select id="settings-density" data-setting="density" value={props.density} onChange={(e) => pick(() => props.onDensity(e.target.value as Density), "hataori.density", e.target.value)}><option value="dense">{t("tree.dense")}</option><option value="normal">{t("tree.normal")}</option></select></SettingsRow>
        <SettingsRow label={<span id="settings-language-label">{t("settings.language")}</span>}>
          <div className="settings-language" role="radiogroup" aria-labelledby="settings-language-label" aria-describedby="settings-language-note">
            {(["en", "ja"] as const).map(choice => <label key={choice}><input type="radio" name="settings-language" value={choice} checked={lang === choice} onChange={() => location.assign(languageURL(choice))} />{t(choice === "en" ? "settings.english" : "settings.japanese")}</label>)}
          </div>
          <p id="settings-language-note" className="muted">{t("settings.languageReload")}</p>
        </SettingsRow>
        <SettingsRow label={t("settings.notifications")}><p className="muted">{t("settings.noNotifications")}</p></SettingsRow>
      </section> : category === "layout" ? <section>
        <SettingsRow label={<label htmlFor="settings-tree">{t("nav.channelPane")}</label>}><input id="settings-tree" type="checkbox" data-setting="tree" checked={props.layout.tree} onChange={(e) => pick(() => props.onLayout({ ...props.layout, tree: e.target.checked }), "hataori.layout", JSON.stringify({ ...props.layout, tree: e.target.checked }))} /></SettingsRow>
        <SettingsRow label={<label htmlFor="settings-details">{t("nav.detailsPane")}</label>}><input id="settings-details" type="checkbox" data-setting="details" checked={props.layout.details} onChange={(e) => pick(() => props.onLayout({ ...props.layout, details: e.target.checked }), "hataori.layout", JSON.stringify({ ...props.layout, details: e.target.checked }))} /></SettingsRow>
      </section> : category === "account" ? <SettingsAccount me={props.me} signedOut={props.signedOut} /> : <SettingsAdministration {...props} category={category} />}
      {result && <p role="status" data-preference-result={result}>{t(result === "kept" ? "settings.kept" : "settings.pageOnly")}</p>}
    </div>
  </main>;
}
