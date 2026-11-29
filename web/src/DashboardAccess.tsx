import { useEffect, useRef, useState } from "react";
import { t } from "./catalog";
import { authorized } from "./session";

type Decision = "pending" | "approved" | "denied" | "revoked" | "superseded" | "authorization_changed";
interface RequestStatus {
  reference: string;
  version: string;
  requester: string;
  identity: string;
  scope: string;
  route: string;
  state: Decision;
}
const path = "/api/dashboard-access";

// This page is an adapter of the shared decision operation. No grant/link is
// kept here; every click is checked against current server authority again.
export function DashboardAccess() {
  const [may, setMay] = useState(false);
  const [reference, setReference] = useState("");
  const [version, setVersion] = useState("");
  const [status, setStatus] = useState<RequestStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    let current = true;
    void fetch(path, authorized({ credentials: "omit", cache: "no-store" }))
      .then(async (r) => { if (current && r.ok) setMay(((await r.json()) as { may?: boolean }).may === true); })
      .catch(() => {});
    return () => { current = false; };
  }, []);
  if (!may) return null;
  const exact = status !== null && status.reference === reference && status.version === version;
  const act = async (action: "request-review" | "approve" | "deny" | "revoke") => {
    if (action !== "request-review" && !exact) return;
    setBusy(true);
    setError(false);
    try {
      const r = await fetch(path, authorized({ method: "POST", credentials: "omit", cache: "no-store", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ action, reference, version }) }));
      if (!r.ok) throw new Error();
      const next = (await r.json()) as RequestStatus;
      setStatus(next);
      setReference(next.reference);
      setVersion(next.version);
    } catch {
      setStatus(null);
      setError(true);
    } finally { setBusy(false); }
  };
  return <>
    <button type="button" className="passkeys-open" data-tool="dashboard-access" onClick={() => dialog.current?.showModal()}>{t("access.open")}</button>
    <dialog ref={dialog} className="passkeys" aria-label={t("access.title")}>
      <h2>{t("access.title")}</h2>
      <p>{t("access.explain")}</p>
      <label>{t("access.reference")}<input value={reference} onChange={(e) => { setReference(e.target.value); setStatus(null); }} /></label>
      <label>{t("access.version")}<input value={version} onChange={(e) => { setVersion(e.target.value); setStatus(null); }} /></label>
      <button type="button" disabled={busy || !reference} onClick={() => void act("request-review")}>{t("access.review")}</button>
      {status && <dl>
        <dt>{t("access.requester")}</dt><dd>{status.requester}</dd>
        <dt>{t("access.identity")}</dt><dd>{status.identity}</dd>
        <dt>{t("access.scope")}</dt><dd>{status.scope}</dd>
        <dt>{t("access.route")}</dt><dd>{status.route}</dd>
        <dt>{t("access.decision")}</dt><dd>{t(`access.${status.state}`)}</dd>
      </dl>}
      {error && <p role="alert">{t("access.error")}</p>}
      <div className="passkeys-actions">
        <button type="button" disabled={busy || !exact || status?.state !== "pending"} onClick={() => void act("approve")}>{t("access.approve")}</button>
        <button type="button" disabled={busy || !exact || status?.state !== "pending"} onClick={() => void act("deny")}>{t("access.deny")}</button>
        <button type="button" disabled={busy || !exact || status?.state !== "approved"} onClick={() => void act("revoke")}>{t("access.revoke")}</button>
        <button type="button" onClick={() => dialog.current?.close()}>{t("access.close")}</button>
      </div>
    </dialog>
  </>;
}
