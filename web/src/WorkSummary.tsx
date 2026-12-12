import type { ThreadInfo } from "./api";
import type { OpenRequest } from "./Answers";
import { type Key, t } from "./catalog";
import { folderIdentity, type FolderIdentity, useDesktopBinding } from "./desktop-work";
import { stateName, when } from "./format";
import "./workSummary.css";

function native(): boolean {
  return typeof location !== "undefined" && location.origin === "hataori-desktop://instance";
}

function folderLine(f: FolderIdentity): string {
  switch (f.kind) {
    case "repository":
      return f.text ? t("desktop.work.folderRepository", { repo: f.text }) : t("desktop.work.folderRepositoryHidden");
    case "chosen":
      return t("desktop.work.folderChosen", { id: f.id });
    case "managed":
      return t("desktop.work.folderManaged");
    default:
      return t("desktop.work.folderUnknown");
  }
}

// NativeWork puts the recorded request, the server's state and the working
// folder before the recorded output. It shows no step, percentage or estimate:
// only the state the server reports, the requests it reports open, and the
// last output with its time. offline stays true after losing the event
// stream until the list refresh succeeds on the new connection. Only a
// refreshed, connected observation shows the running mark; unknown shows neither.
function NativeWork({ x, requests, offline }: { x: ThreadInfo; requests: readonly OpenRequest[]; offline?: boolean }) {
  const folder = folderIdentity(x, useDesktopBinding());
  return (
    <section className="work-summary" data-work-summary={x.id} aria-label={t("work.output")}>
      {x.title && (
        <p className="desktop-work-request" data-work-request="">
          <span>{t("desktop.work.request")}</span> {x.title}
        </p>
      )}
      <p className={`desktop-work-state state-${x.state}`} data-work-state={x.state}>
        {x.state === "running" && offline === false && <span className="desktop-work-pulse" aria-hidden="true" />}
        <strong>{stateName(x.state)}</strong> {t(`desktop.work.state.${x.state}` as Key)}
      </p>
      {offline && (
        <p className="desktop-work-offline" data-work-offline="">
          {t("desktop.work.offline")}
        </p>
      )}
      <p className="desktop-work-folder" data-work-folder={folder.kind}>
        <span>{t("desktop.work.folder")}</span> {folderLine(folder)}
      </p>
      {requests.map((r) => (
        <p key={r.id} data-summary-request={r.id}>
          <strong>{t(r.approval ? "details.approval" : "details.question")}</strong> {t("work.awaiting", { text: r.text || t("work.requestUnknown") })}
        </p>
      ))}
      <div className="desktop-output-heading">
        <h3>{t("work.output")}</h3>
        <time dateTime={x.updated}>{t("work.recorded", { time: when(x.updated) })}</time>
      </div>
      <p className="desktop-output">{x.last || t("work.noOutput")}</p>
      <p className="desktop-output-note">{t("work.snapshot")}</p>
    </section>
  );
}

// State remains in the original pane header, including the machine owner's
// availability UI. Last output is explicitly historical; no task is guessed.
export function WorkSummary({ x, requests, offline }: { x: ThreadInfo; requests: readonly OpenRequest[]; offline?: boolean }) {
  if (native()) return <NativeWork x={x} requests={requests} offline={offline} />;
  return <section className="work-summary" data-work-summary={x.id} aria-label={t("work.output")}>
    <p className="muted"><time dateTime={x.updated}>{t("work.recorded", { time: when(x.updated) })}</time></p>
    {requests.map(r => <p key={r.id} data-summary-request={r.id}><strong>{t(r.approval ? "details.approval" : "details.question")}</strong> {t("work.awaiting", { text: r.text || t("work.requestUnknown") })}</p>)}
    {x.last ? <details className="work-last"><summary>{t("work.output")}<span>{x.last}</span></summary><p>{x.last}</p></details> : <p>{t("work.noOutput")}</p>}
    <p className="muted">{t("work.snapshot")}</p>
  </section>;
}
