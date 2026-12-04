import type { ThreadInfo } from "./api";
import type { OpenRequest } from "./Answers";
import { t } from "./catalog";
import { when } from "./format";
import "./workSummary.css";

// State remains in the original pane header, including the machine owner's
// availability UI. Last output is explicitly historical; no task is guessed.
export function WorkSummary({ x, requests }: { x: ThreadInfo; requests: readonly OpenRequest[] }) {
  if (typeof location !== "undefined" && location.origin === "hataori-desktop://instance") {
    return <section className="work-summary" data-work-summary={x.id} aria-label={t("work.output")}>
      <div className="desktop-output-heading"><h3>{t("work.output")}</h3><time dateTime={x.updated}>{t("work.recorded", { time: when(x.updated) })}</time></div>
      {requests.map(r => <p key={r.id} data-summary-request={r.id}><strong>{t(r.approval ? "details.approval" : "details.question")}</strong> {t("work.awaiting", { text: r.text || t("work.requestUnknown") })}</p>)}
      <p className="desktop-output">{x.last || t("work.noOutput")}</p>
      <p className="desktop-output-note">{t("work.snapshot")}</p>
    </section>;
  }
  return <section className="work-summary" data-work-summary={x.id} aria-label={t("work.output")}>
    <p className="muted"><time dateTime={x.updated}>{t("work.recorded", { time: when(x.updated) })}</time></p>
    {requests.map(r => <p key={r.id} data-summary-request={r.id}><strong>{t(r.approval ? "details.approval" : "details.question")}</strong> {t("work.awaiting", { text: r.text || t("work.requestUnknown") })}</p>)}
    {x.last ? <details className="work-last"><summary>{t("work.output")}<span>{x.last}</span></summary><p>{x.last}</p></details> : <p>{t("work.noOutput")}</p>}
    <p className="muted">{t("work.snapshot")}</p>
  </section>;
}
