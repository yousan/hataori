import { useState } from "react";
import { actCheck } from "./attach";
import { authorized } from "./session";
import type { ScopeInfo } from "./api";
import { t } from "./catalog";

const path = "/api/settings/conversation-limit";
type Limit = { scope: string; configured: number; limit: number; version: string };
async function response(r: Response, scope: string): Promise<Limit> {
  if (!r.ok) throw Error();
  const value: Limit = await r.json();
  if (value.scope !== scope || typeof value.version !== "string" || !value.version || !Number.isInteger(value.configured) || value.configured < 1 || !Number.isInteger(value.limit) || value.limit < 1) throw Error();
  return value;
}
async function read(scope: string) {
  return response(await fetch(`${path}?${new URLSearchParams({ scope })}`, authorized()), scope);
}
async function write(scope: string, version: string, limit: number) {
  const post = () => fetch(path, authorized({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ scope, version, limit, confirm: limit }) }));
  let r = await post();
  if (r.status === 428) { if (await actCheck()) throw Error(); r = await post(); }
  return response(r, scope);
}

export function ConversationLimitSettings({ scopes }: { scopes: ScopeInfo[] }) {
  const [scope, setScope] = useState("");
  return <section data-conversation-limit-settings>
    <h2>{t("conversationLimit.title")}</h2><p>{t("conversationLimit.explain")}</p>
    <label className="settings-row"><span className="settings-label">{t("conversationLimit.scope")}</span><select value={scope} onChange={e => setScope(e.target.value)}>
      <option value="">{t("conversationLimit.choose")}</option>
      {scopes.map(s => <option key={s.key} value={s.key}>{s.name || s.key}</option>)}
    </select></label>
    {scope && scopes.some(s => s.key === scope) && <ConversationLimitEditor key={scope} scope={scope} />}
  </section>;
}

function ConversationLimitEditor({ scope }: { scope: string }) {
  const [current, setCurrent] = useState<Limit | null>(null);
  const [limit, setLimit] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<"saved" | "error" | null>(null);
  const load = async () => {
    setBusy(true); setResult(null); setCurrent(null); setConfirmed(false);
    try { const p = await read(scope); setCurrent(p); setLimit(String(p.limit)); }
    catch { setResult("error"); }
    finally { setBusy(false); }
  };
  const cap = Number(limit);
  const valid = Number.isInteger(cap) && cap >= 1 && cap <= 64;
  const save = async () => {
    if (!current || busy || !confirmed || !valid) return;
    setBusy(true); setResult(null); setConfirmed(false);
    try {
      const committed = await write(scope, current.version, cap);
      const actual = await read(scope);
      if (committed.limit !== cap || actual.limit !== cap || actual.version !== committed.version || actual.configured !== committed.configured) throw Error();
      setCurrent(actual); setResult("saved");
    } catch { setCurrent(null); setResult("error"); }
    finally { setBusy(false); }
  };
  return <div>
    <button type="button" data-conversation-limit="read" disabled={busy} onClick={() => void load()}>{t("conversationLimit.read")}</button>
    {current && <form onSubmit={e => { e.preventDefault(); void save(); }}>
      <p>{t("conversationLimit.current", { limit: current.limit, configured: current.configured })}</p>
      <label className="settings-row"><span className="settings-label">{t("conversationLimit.limit")}</span><input data-conversation-limit="input" type="number" min="1" max="64" step="1" value={limit} disabled={busy} onChange={e => { setLimit(e.target.value); setConfirmed(false); setResult(null); }} /></label>
      <label className="settings-confirm"><input data-conversation-limit="confirm" type="checkbox" checked={confirmed} disabled={busy || !valid} onChange={e => setConfirmed(e.target.checked)} />{t("conversationLimit.confirm", { before: current.limit, after: limit })}</label>
      <button type="submit" data-conversation-limit="save" disabled={busy || !valid || !confirmed}>{t("conversationLimit.save")}</button>
    </form>}
    {result && <p role="status" data-conversation-limit-result={result}>{t(result === "saved" ? "conversationLimit.saved" : "conversationLimit.error", { limit: current?.limit ?? 0 })}</p>}
  </div>;
}
