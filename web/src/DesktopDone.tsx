import { useEffect, useRef, useState } from "react";
import type { Event, ThreadInfo } from "./api";
import { t } from "./catalog";
import type { CompletedTurn } from "./desktop-done";
import { useCompletedTurn, useDesktopActions } from "./desktopDoneHook";
import { openDesktopFolder } from "./desktop-home";
import { folderIdentity, type FolderIdentity, isNativeDesktop, useDesktopBinding } from "./desktop-work";
import { folderLine } from "./desktopFolderText";
import { when } from "./format";

// CompletedView is the compact end-of-turn card. It says what the record
// proves, that the turn ended as completed with no background work left, and
// no more: not that the work is right, nor that anything outside the thread
// happened. The result is the turn's own final text, as recorded. Each action
// is offered only when it can be done; Open folder only for a folder the app
// itself holds for this task.
export function CompletedView(props: {
  done: CompletedTurn;
  folder: FolderIdentity;
  onFollowUp?: () => void;
  onNewRequest?: () => void;
  onOpenFolder?: () => void;
  opening?: boolean;
  refused?: boolean;
}) {
  const { done, folder, onFollowUp, onNewRequest, onOpenFolder, opening, refused } = props;
  const mayOpen = folder.kind === "managed" || folder.kind === "chosen";
  return (
    <section className="desktop-done" data-done-turn={`${done.session}:${done.turn}`} aria-label={t("desktop.done.label")}>
      <div className="desktop-output-heading">
        <h3>{t("desktop.done.title")}</h3>
        <time dateTime={done.time}>{t("work.recorded", { time: when(done.time) })}</time>
      </div>
      <p className="desktop-done-proof">{t("desktop.done.proof")}</p>
      {done.result.kind === "text" ? (
        <p className="desktop-output" data-done-result="text">
          {done.result.text}
        </p>
      ) : (
        <p className="desktop-done-missing" data-done-result={done.result.kind}>
          {t(done.result.kind === "withheld" ? "desktop.done.withheld" : done.result.kind === "unread" ? "desktop.done.unread" : "desktop.done.noResult")}
        </p>
      )}
      <p className="desktop-work-folder" data-done-folder={folder.kind}>
        <span>{t("desktop.work.folder")}</span> {folderLine(folder)}
      </p>
      <div className="desktop-done-actions">
        {onFollowUp && (
          <button type="button" className="desktop-secondary" data-done-action="follow-up" onClick={onFollowUp}>
            {t("desktop.done.followUp")}
          </button>
        )}
        {onNewRequest && (
          <button type="button" className="desktop-secondary" data-done-action="new-request" onClick={onNewRequest}>
            {t("desktop.setup.newRequest")}
          </button>
        )}
        {mayOpen && onOpenFolder && (
          <button type="button" className="desktop-secondary" data-done-action="open-folder" disabled={opening} onClick={onOpenFolder}>
            {t("desktop.done.openFolder")}
          </button>
        )}
      </div>
      {refused && (
        <p className="desktop-work-offline" role="status" data-done-refused="">
          {t("desktop.done.openRefused")}
        </p>
      )}
      <p className="desktop-output-note">{t("desktop.done.history")}</p>
    </section>
  );
}

function Done(props: { x: ThreadInfo; subscribe: (f: (e: Event) => void) => () => void; opens: number; offline?: boolean; onFollowUp?: () => void }) {
  const { x, subscribe, opens, offline, onFollowUp } = props;
  const done = useCompletedTurn(x, subscribe, opens);
  const folder = folderIdentity(x, useDesktopBinding());
  const actions = useDesktopActions();
  const [opening, setOpening] = useState(false);
  const [refused, setRefused] = useState(false);
  const gone = useRef(false);
  useEffect(() => {
    gone.current = false; // also when React mounts it again, as Strict Mode does
    return () => {
      gone.current = true;
    };
  }, []);
  useEffect(() => setRefused(false), [x.id]);
  if (!done || offline !== false) return null;
  const open = async () => {
    if (opening) return;
    setOpening(true);
    setRefused(false);
    try {
      await openDesktopFolder(x.id);
    } catch {
      if (!gone.current) setRefused(true);
    } finally {
      if (!gone.current) setOpening(false);
    }
  };
  return (
    <CompletedView
      key={done.pos}
      done={done}
      folder={folder}
      onFollowUp={onFollowUp}
      onNewRequest={actions?.newRequest}
      onOpenFolder={actions?.folderThread === x.id ? () => void open() : undefined}
      opening={opening}
      refused={refused}
    />
  );
}

// DesktopDone is the native app's completed-turn card for the thread. The web
// dashboard shows none, and reads nothing for it.
export function DesktopDone(props: { x: ThreadInfo; subscribe: (f: (e: Event) => void) => () => void; opens: number; offline?: boolean; onFollowUp?: () => void }) {
  if (!isNativeDesktop()) return null;
  return <Done key={props.x.id} {...props} />;
}
