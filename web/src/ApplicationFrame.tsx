import type { ReactNode } from "react";
import { t } from "./catalog";
import { SignInNotice } from "./Passkeys";
import "./applicationNavigation.css";

export type ApplicationView = "work" | "overview" | "settings" | `plugin:${string}`;

// Keep every view mounted and at its normal size. Navigation must not close a
// terminal, discard a draft, or reset the table/tree's scroll position.
export function ApplicationFrame(props: {
  view: ApplicationView;
  onView: (view: ApplicationView) => void;
  narrow: boolean;
  signedOut: boolean;
  refused: boolean;
  children: ReactNode;
  overview: ReactNode;
  settings: ReactNode;
  status: ReactNode;
  plugins?: { key: `plugin:${string}`; label: string; panel: ReactNode }[];
}) {
  const labels = { work: t("nav.work"), overview: t("nav.overview"), settings: t("nav.settings") };
  const entries = [
    { key: "work", label: labels.work, panel: props.children },
    { key: "overview", label: labels.overview, panel: props.overview },
    ...props.plugins ?? [],
    { key: "settings", label: labels.settings, panel: props.settings },
  ];
  const selected = entries.some((entry) => entry.key === props.view) ? props.view : "work";
  return <div className={props.narrow ? "shell narrow" : "shell"} data-layout={props.narrow ? "narrow" : "wide"}>
    <SignInNotice signedOut={props.signedOut} refused={props.refused} />
    <nav className="application-nav" aria-label={t("nav.label")}>
      {entries.map((entry) => <button key={entry.key} type="button" data-app-view={entry.key} data-plugin-tab={entry.key.startsWith("plugin:") ? true : undefined} aria-pressed={selected === entry.key} onClick={() => props.onView(entry.key as ApplicationView)}>
        {entry.key === "settings" && <span aria-hidden="true">{t("nav.gear")}</span>} {entry.label}
      </button>)}
    </nav>
    <div className="application-stage">
      {entries.map((entry) => <section key={entry.key} className="application-view" data-app-panel={entry.key} data-active={selected === entry.key} aria-label={entry.label} aria-hidden={selected !== entry.key} inert={selected !== entry.key}>
        {entry.panel}
      </section>)}
    </div>
    {props.status}
  </div>;
}
