import type { ReactNode } from "react";
import { t } from "./catalog";
import { SignInNotice } from "./Passkeys";
import "./applicationNavigation.css";

export type ApplicationView = "work" | "overview" | "settings";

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
}) {
  const labels = { work: t("nav.work"), overview: t("nav.overview"), settings: t("nav.settings") };
  return <div className={props.narrow ? "shell narrow" : "shell"} data-layout={props.narrow ? "narrow" : "wide"}>
    <SignInNotice signedOut={props.signedOut} refused={props.refused} />
    <nav className="application-nav" aria-label={t("nav.label")}>
      {(["work", "overview", "settings"] as const).map((view) => <button key={view} type="button" data-app-view={view} aria-pressed={props.view === view} onClick={() => props.onView(view)}>
        {view === "settings" && <span aria-hidden="true">{t("nav.gear")}</span>} {labels[view]}
      </button>)}
    </nav>
    <div className="application-stage">
      {(["work", "overview", "settings"] as const).map((view) => <section key={view} className="application-view" data-app-panel={view} data-active={props.view === view} aria-label={labels[view]} aria-hidden={props.view !== view} inert={props.view !== view}>
        {view === "work" ? props.children : view === "overview" ? props.overview : props.settings}
      </section>)}
    </div>
    {props.status}
  </div>;
}
