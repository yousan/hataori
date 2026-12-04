import { useEffect, useRef, useState, type FormEvent } from "react";
import { App } from "./App";
import { DesktopDiscord } from "./DesktopDiscord";
import { DesktopBrand } from "./DesktopBrand";
import { t } from "./catalog";
import { DesktopActionsContext } from "./desktopDoneHook";
import { desktopRequest, loadDesktopDraft, openDesktopThread, desktopText, desktopExamples, desktopExamplesVisible, applyDesktopExample, DesktopDraftWriter, type DesktopDraft } from "./desktop-home";
import { bindDesktopTask, forgetDesktopTasks } from "./desktop-work";
import desktopStyles from "./desktop.css?inline";

export function DesktopExamples({ draft, disabled, pick }: { draft: DesktopDraft | null; disabled: boolean; pick: (text: string) => void }) {
  if (!desktopExamplesVisible(draft)) return null;
  return <section className="desktop-examples" aria-labelledby="desktop-examples-heading">
    <h2 id="desktop-examples-heading">{t("desktop.example.heading")}</h2>
    <ul>{desktopExamples.map(example => <li key={example.id}>
      <button type="button" disabled={disabled} onClick={() => pick(t(example.text))}>{t(example.title)}</button>
    </li>)}</ul>
  </section>;
}

export function DesktopHome() {
  const [draft, setDraft] = useState<DesktopDraft | null>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [needsAgent, setNeedsAgent] = useState(false);
  const [executionUnavailable, setExecutionUnavailable] = useState(false);
  const [limited, setLimited] = useState(false);
  const [repository, setRepository] = useState(false);
  const [settings, setSettings] = useState(false);
  const [discord, setDiscord] = useState(false);
  const [activity, setActivity] = useState(false);
  const [hasActivity, setHasActivity] = useState(false);
  const [closing, setClosing] = useState(false);
  const closingRef = useRef(false);
  const latest = useRef<DesktopDraft | null>(null);
  const request = useRef<HTMLTextAreaElement>(null);
  const active = useRef<Promise<void> | undefined>(undefined);
  const beginAction = () => {
    let finish = () => {};
    const done = new Promise<void>(resolve => { finish = resolve; });
    active.current = done;
    return () => { finish(); if (active.current === done) active.current = undefined; };
  };
  // The task view names the working folder only of the thread this draft started.
  useEffect(() => {
    if (draft?.thread !== undefined) bindDesktopTask(draft.thread, draft.folder);
  }, [draft?.thread, draft?.folder]);
  useEffect(() => forgetDesktopTasks, []);
  const changeDraft = (value: DesktopDraft) => { latest.current = value; setDraft(value); };
  const writer = useRef(new DesktopDraftWriter(desktopRequest));
  useEffect(() => window.hataoriNative?.onQuit?.(async phase => {
    if (phase === "cancel") { closingRef.current = false; setClosing(false); return; }
    closingRef.current = true; setClosing(true);
    await writer.current.flush(() => latest.current, active.current);
  }), []);
  useEffect(() => {
    let closed = false;
    loadDesktopDraft().then(r => { if (!closed && r.draft) changeDraft(r.draft); }, () => { if (!closed) setFailed(true); });
    return () => { closed = true; };
  }, []);
  useEffect(() => {
    if (!draft || draft.thread || busy || closingRef.current) return;
    writer.current.save(draft).catch(() => setFailed(true));
  }, [draft, busy]);
  const pickExample = (text: string) => {
    if (!draft || busy || closingRef.current) return;
    const next = applyDesktopExample(draft, text);
    if (next === draft) return;
    setLimited(false);
    changeDraft(next);
    // The example is only a starting point: put the cursor where the person edits it.
    requestAnimationFrame(() => request.current?.focus());
  };
  const openThread = (thread?: number) => {
    openDesktopThread(thread);
    setActivity(true);
    setHasActivity(true);
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!draft || busy || active.current || closingRef.current) return;
    const finish = beginAction();
    setBusy(true); setFailed(false); setNeedsAgent(false); setExecutionUnavailable(false);
    try {
      if (!draft.thread) await writer.current.save(draft);
      const r = await desktopRequest({ action: "start", key: draft.key });
      if (r.draft) changeDraft(r.draft);
      setNeedsAgent(r.status === "needs_agent");
      setExecutionUnavailable(r.status === "execution_unavailable");
      if (r.status === "started") openThread(r.draft?.thread);
    } catch { setFailed(true); }
    finally { setBusy(false); finish(); }
  };
  const choose = async () => {
    if (!draft || busy || active.current || closingRef.current) return;
    const finish = beginAction();
    setBusy(true);
    try { await writer.current.save(draft); const r = await desktopRequest({ action: "choose-folder" }); if (r.folder) { const next = { ...draft, folder: r.folder, repository: "" }; changeDraft(next); await writer.current.save(next); } }
    catch { setFailed(true); }
    finally { setBusy(false); finish(); }
  };
  const fresh = async () => {
    if (busy || active.current || closingRef.current) return;
    const finish = beginAction();
    setBusy(true);
    try { if (draft && !draft.thread) await writer.current.save(draft); const r = await desktopRequest({ action: "new" }); if (r.draft) changeDraft(r.draft); setNeedsAgent(false); setExecutionUnavailable(false); setLimited(false); }
    catch { setFailed(true); }
    finally { setBusy(false); finish(); }
  };
  // From a task's view: go to the composer. A draft that was not sent stays
  // as it is, and is not replaced; a request that was sent stays in its task.
  const newRequest = async () => {
    if (busy || active.current || closingRef.current) return;
    if (draft?.thread) await fresh();
    setActivity(false);
  };
  return <DesktopActionsContext.Provider value={{ newRequest: () => void newRequest(), folderThread: draft?.thread }}><div className="desktop-shell" inert={closing}>
    <style>{desktopStyles}</style>
    <header className="desktop-header">
      <DesktopBrand />
      <nav>
        {activity
          ? <button type="button" onClick={() => setActivity(false)}>{t("desktop.setup.home")}</button>
          : <>
            <button type="button" onClick={() => openThread(draft?.thread)}>{t("desktop.setup.activity")}</button>
            <button type="button" onClick={() => setSettings(!settings)}>{t("nav.settings")}</button>
          </>}
      </nav>
    </header>
    <div style={{ display: activity ? "none" : "contents" }}>
      <main className="desktop-home"><div className="desktop-composer">
        <h1>{t("desktop.setup.prompt")}</h1>
        <form onSubmit={submit}>
          <label className="desktop-request-label">{t("desktop.setup.request")}<textarea ref={request} maxLength={32768} value={draft?.text ?? ""} readOnly={!draft || busy || !!draft.thread} onChange={e => { if (draft && !closingRef.current) { const text = desktopText(e.target.value); setLimited(text !== e.target.value); changeDraft({ ...draft, text }); } }} /></label>
          {limited && <p role="alert">{t("desktop.setup.textLimit")}</p>}
          <div className="desktop-request-actions">
            {draft?.thread && <button className="desktop-secondary" type="button" onClick={fresh} disabled={busy}>{t("desktop.setup.newRequest")}</button>}
            <button className="desktop-send" disabled={!draft || busy || !draft.text.trim()}>{t(busy ? "desktop.setup.working" : "desktop.setup.run")}</button>
          </div>
          <div className="desktop-optional">
            <button className="desktop-folder" type="button" onClick={choose} disabled={!draft || busy || !!draft.thread}>{t("desktop.setup.folder")}<span className="desktop-optional-tag">{t("desktop.setup.optional")}</span></button>
            <button type="button" disabled={busy || !!draft?.thread} onClick={() => setRepository(!repository)}>{t("desktop.setup.openRepository")}</button>
          </div>
          {draft?.folder && <p>{t("desktop.setup.folderSelected")}</p>}
          {repository && <p><label>{t("desktop.setup.repository")}<input maxLength={2048} readOnly={!draft || busy || !!draft.thread} value={draft?.repository ?? ""} onChange={e => draft && !closingRef.current && changeDraft({ ...draft, repository: e.target.value, folder: "" })} /></label></p>}
        </form>
        <DesktopExamples draft={draft} disabled={busy} pick={pickExample} />
        {needsAgent && <p role="alert">{t("desktop.setup.installAgent")}</p>}
        {executionUnavailable && <p role="alert">{t("desktop.setup.executionUnavailable")}</p>}
        {failed && <p role="alert">{t("desktop.setup.unavailable")}</p>}
        {settings && <section className="desktop-settings">
          <button type="button" onClick={() => setDiscord(!discord)}>{t("desktop.setup.connectDiscord")}</button>
          {discord && <DesktopDiscord close={() => setDiscord(false)} />}
        </section>}
      </div></main>
    </div>
    <div className="desktop-activity" style={{ display: activity ? "block" : "none" }}>
      {hasActivity && <App />}
    </div>
  </div></DesktopActionsContext.Provider>;
}
