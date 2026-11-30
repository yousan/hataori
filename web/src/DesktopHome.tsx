import { useEffect, useRef, useState, type FormEvent } from "react";
import { App } from "./App";
import { t } from "./catalog";
import { desktopRequest, loadDesktopDraft, DesktopDraftWriter, type DesktopDraft } from "./desktop-home";

export function DesktopHome() {
  const [draft, setDraft] = useState<DesktopDraft | null>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [needsAgent, setNeedsAgent] = useState(false);
  const [executionUnavailable, setExecutionUnavailable] = useState(false);
  const [refreshAgent, setRefreshAgent] = useState(false);
  const [repository, setRepository] = useState(false);
  const [settings, setSettings] = useState(false);
  const [discord, setDiscord] = useState(false);
  const [activity, setActivity] = useState(false);
  const [hasActivity, setHasActivity] = useState(false);
  const writer = useRef(new DesktopDraftWriter(desktopRequest));
  useEffect(() => {
    let closed = false;
    loadDesktopDraft().then(r => { if (!closed && r.draft) setDraft(r.draft); }, () => { if (!closed) setFailed(true); });
    return () => { closed = true; };
  }, []);
  useEffect(() => {
    if (!draft || draft.thread || busy) return;
    writer.current.save(draft).catch(() => setFailed(true));
  }, [draft, busy]);
  const openThread = (thread?: number) => {
    if (thread) history.replaceState({ ...history.state, hataoriThread: thread }, "");
    setActivity(true);
    setHasActivity(true);
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!draft || busy) return;
    setBusy(true); setFailed(false); setNeedsAgent(false); setExecutionUnavailable(false); setRefreshAgent(false);
    try {
      if (!draft.thread) await writer.current.save(draft);
      const r = await desktopRequest({ action: "start", key: draft.key });
      if (r.draft) setDraft(r.draft);
      setNeedsAgent(r.status === "needs_agent");
      setExecutionUnavailable(r.status === "execution_unavailable");
      setRefreshAgent(r.status === "refresh_agent");
      if (r.status === "started") openThread(r.draft?.thread);
    } catch { setFailed(true); }
    finally { setBusy(false); }
  };
  const choose = async () => {
    if (!draft || busy) return;
    setBusy(true);
    try { await writer.current.save(draft); const r = await desktopRequest({ action: "choose-folder" }); if (r.folder) { const next = { ...draft, folder: r.folder, repository: "" }; await writer.current.save(next); setDraft(next); } }
    catch { setFailed(true); }
    finally { setBusy(false); }
  };
  const fresh = async () => {
    if (busy) return;
    setBusy(true);
    try { if (draft && !draft.thread) await writer.current.save(draft); const r = await desktopRequest({ action: "new" }); if (r.draft) setDraft(r.draft); setNeedsAgent(false); setExecutionUnavailable(false); setRefreshAgent(false); }
    catch { setFailed(true); }
    finally { setBusy(false); }
  };
  return <>
    <div style={{ display: activity ? "none" : "contents" }}>
      <main>
        <nav>
          <button type="button" onClick={() => openThread(draft?.thread)}>{t("desktop.setup.activity")}</button>
          <button type="button" onClick={() => setSettings(!settings)}>{t("nav.settings")}</button>
        </nav>
        <h1>{t("desktop.setup.prompt")}</h1>
        <form onSubmit={submit}>
          <p><label>{t("desktop.setup.request")}<textarea maxLength={32768} value={draft?.text ?? ""} readOnly={!draft || busy || !!draft.thread} onChange={e => draft && setDraft({ ...draft, text: e.target.value })} /></label></p>
          <button type="button" onClick={choose} disabled={!draft || busy || !!draft.thread}>{t("desktop.setup.folder")}</button>
          {draft?.folder && <p>{t("desktop.setup.folderSelected")}</p>}
          <button type="button" disabled={busy || !!draft?.thread} onClick={() => setRepository(!repository)}>{t("desktop.setup.openRepository")}</button>
          {repository && <p><label>{t("desktop.setup.repository")}<input readOnly={!draft || busy || !!draft.thread} value={draft?.repository ?? ""} onChange={e => draft && setDraft({ ...draft, repository: e.target.value, folder: "" })} /></label></p>}
          <button disabled={!draft || busy || !draft.text.trim()}>{t(busy ? "desktop.setup.working" : "desktop.setup.run")}</button>
          {draft?.thread && <button type="button" onClick={fresh} disabled={busy}>{t("desktop.setup.newRequest")}</button>}
        </form>
        {needsAgent && <p role="alert">{t("desktop.setup.installAgent")}</p>}
        {executionUnavailable && <p role="alert">{t("desktop.setup.executionUnavailable")}</p>}
        {refreshAgent && <p role="alert">{t("desktop.setup.refreshAgent")}</p>}
        {failed && <p role="alert">{t("desktop.setup.unavailable")}</p>}
        {settings && <section>
          <button type="button" onClick={() => setDiscord(!discord)}>{t("desktop.setup.connectDiscord")}</button>
          {discord && <p>{t("desktop.setup.discordInstructions")}</p>}
        </section>}
      </main>
    </div>
    <div style={{ display: activity ? "contents" : "none" }}>
      <button type="button" onClick={() => setActivity(false)}>{t("desktop.setup.home")}</button>
      {hasActivity && <App />}
    </div>
  </>;
}
