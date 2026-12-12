import { useState } from "react";
import { actCheck } from "./attach";
import { authorized } from "./session";
import type { TrustedFile } from "./api";
import { t } from "./catalog";

const path = "/api/settings/trust-withdrawal";
type Prepared = { record: TrustedFile; version: string };
function read(scope: string, id: number) {
  return fetch(`${path}?${new URLSearchParams({ scope, id: String(id) })}`, authorized());
}
async function prepare(scope: string, id: number): Promise<Prepared> {
  const r = await read(scope, id);
  if (!r.ok) throw Error();
  const p: Prepared = await r.json();
  if (!p.record || p.record.scope !== scope || p.record.id !== id || !Number.isSafeInteger(id) || id <= 0 || typeof p.version !== "string" || !p.version || [p.record.repo, p.record.file, p.record.by].some(x => typeof x !== "string")) throw Error();
  return p;
}
async function withdraw(p: Prepared) {
  const { scope, id } = p.record;
  const post = () => fetch(path, authorized({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ scope, id, version: p.version, confirm: id }) }));
  let r = await post();
  if (r.status === 428) { if (await actCheck()) throw Error(); r = await post(); }
  if (!r.ok) throw Error();
  const receipt = await r.json();
  if (receipt.scope !== scope || receipt.id !== id || receipt.removed !== true) throw Error();
  if ((await read(scope, id)).status !== 404) throw Error();
}

export function TrustWithdrawal({ record, onRemoved }: { record: TrustedFile; onRemoved: (record: TrustedFile) => void }) {
  const [current, setCurrent] = useState<Prepared | null>(null);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const load = async () => {
    setBusy(true); setCurrent(null); setConfirmed(false); setFailed(false);
    try { setCurrent(await prepare(record.scope, record.id)); }
    catch { setFailed(true); }
    finally { setBusy(false); }
  };
  const remove = async () => {
    if (!current || !confirmed || busy) return;
    setBusy(true); setFailed(false); setConfirmed(false);
    try { await withdraw(current); setCurrent(null); onRemoved(current.record); }
    catch { setCurrent(null); setFailed(true); }
    finally { setBusy(false); }
  };
  return <div data-trust-withdrawal={record.id}>
    <button type="button" data-trust-withdrawal-action="read" disabled={busy} onClick={() => void load()}>{t("trustWithdrawal.read")}</button>
    {current && <div>
      <label><input type="checkbox" data-trust-withdrawal-action="confirm" checked={confirmed} disabled={busy} onChange={e => setConfirmed(e.target.checked)} />{t("trustWithdrawal.confirm", { scope: current.record.scope, repo: current.record.repo, file: current.record.file, id: current.record.id })}</label>
      <button type="button" data-trust-withdrawal-action="withdraw" disabled={busy || !confirmed} onClick={() => void remove()}>{t("trustWithdrawal.withdraw")}</button>
    </div>}
    {failed && <p role="status" data-trust-withdrawal-error>{t("trustWithdrawal.error")}</p>}
  </div>;
}
