import { useState } from "react";
import { t } from "./catalog";
import type { Layout } from "./layout";
import type { Density } from "./Tree";
import type { Theme } from "./theme";

// These call the same browser choices as Work's existing tools. Account and
// administrator settings remain in their existing entry points for child 3.
export function DashboardSettings(props: {
  theme: Theme;
  onTheme: (theme: Theme) => void;
  density: Density;
  onDensity: (density: Density) => void;
  layout: Layout;
  onLayout: (layout: Layout) => void;
}) {
  const [category, setCategory] = useState<"personal" | "layout">("personal");
  return <main className="dashboard-settings">
    <nav className="settings-categories" aria-label={t("nav.settingsCategories")}>
      <h1>{t("nav.settings")}</h1>
      <button type="button" data-settings-category="personal" aria-pressed={category === "personal"} onClick={() => setCategory("personal")}>{t("nav.personal")}</button>
      <button type="button" data-settings-category="layout" aria-pressed={category === "layout"} onClick={() => setCategory("layout")}>{t("nav.layout")}</button>
    </nav>
    <div className="settings-form">
      {category === "personal" ? <fieldset>
        <legend>{t("nav.personal")}</legend>
        <label>{t("nav.theme")}<select data-setting="theme" value={props.theme} onChange={(e) => props.onTheme(e.target.value as Theme)}><option value="light">{t("theme.light")}</option><option value="dark">{t("theme.dark")}</option></select></label>
        <label>{t("tree.density")}<select data-setting="density" value={props.density} onChange={(e) => props.onDensity(e.target.value as Density)}><option value="dense">{t("tree.dense")}</option><option value="normal">{t("tree.normal")}</option></select></label>
      </fieldset> : <fieldset>
        <legend>{t("nav.layout")}</legend>
        <label><input type="checkbox" data-setting="tree" checked={props.layout.tree} onChange={(e) => props.onLayout({ ...props.layout, tree: e.target.checked })} />{t("nav.channelPane")}</label>
        <label><input type="checkbox" data-setting="details" checked={props.layout.details} onChange={(e) => props.onLayout({ ...props.layout, details: e.target.checked })} />{t("nav.detailsPane")}</label>
      </fieldset>}
    </div>
  </main>;
}
