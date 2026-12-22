import { useState } from "react";
import { actCheck } from "./attach";
import { authorized } from "./session";
import type { ScopeInfo } from "./api";
import { t } from "./catalog";

const path = "/api/settings/worker-effort";
const efforts = ["low", "medium", "high", "xhigh", "max"] as const;
type Preference = { scope: string; agent: string; effort: string; configured: string; effective: string; version: string };
async function response(r: Response, scope: string): Promise<Preference> {
  if (!r.ok) throw Error();
  const value: Preference = await r.json();
  if (value.scope !== scope || !value.version || [value.agent, value.effort, value.configured, value.effective].some(v => typeof v !== "string")) throw Error();
  return value;
}
async function read(scope: string) {
  return response(await fetch(`${path}?${new URLSearchParams({ scope })}`, authorized()), scope);
}
async function write(scope: string, version: string, effort: string) {
  const post = () => fetch(path, authorized({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ scope, version, effort }) }));
  let r = await post();
  if (r.status === 428) { if (await actCheck()) throw Error(); r = await post(); }
  return response(r, scope);
}

export function WorkerEffortSettings({ scopes }: { scopes: ScopeInfo[] }) {
  const [scope, setScope] = useState("");
  return <section data-worker-effort-settings>
    <h2>{t("workerEffort.title")}</h2><p>{t("workerEffort.explain")}</p>
    <label className="settings-row"><span className="settings-label">{t("workerEffort.scope")}</span><select value={scope} onChange={e => setScope(e.target.value)}>
      <option value="">{t("workerEffort.choose")}</option>
      {scopes.map(s => <option key={s.key} value={s.key}>{s.name || s.key}</option>)}
    </select></label>
    {scope && scopes.some(s => s.key === scope) && <WorkerEffortEditor key={scope} scope={scope} />}
  </section>;
}

function WorkerEffortEditor({ scope }: { scope: string }) {
  const [current, setCurrent] = useState<Preference | null>(null);
  const [effort, setEffort] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<"saved" | "error" | null>(null);
  const load = async () => {
    setBusy(true); setResult(null); setCurrent(null);
    try { const p = await read(scope); setCurrent(p); setEffort(p.effort); }
    catch { setResult("error"); }
    finally { setBusy(false); }
  };
  const save = async () => {
    if (!current || busy) return;
    setBusy(true); setResult(null);
    try {
      const committed = await write(scope, current.version, effort);
      const actual = await read(scope);
      if (actual.effort !== effort || actual.agent !== committed.agent || actual.version !== committed.version || actual.effective !== committed.effective) throw Error();
      setCurrent(actual); setResult("saved");
    } catch { setCurrent(null); setResult("error"); }
    finally { setBusy(false); }
  };
  return <div>
    <button type="button" data-worker-effort="read" disabled={busy} onClick={() => void load()}>{t("workerEffort.read")}</button>
    {current && <form onSubmit={e => { e.preventDefault(); void save(); }}>
      <p>{t("workerEffort.current", { agent: current.agent, effort: current.effective || t("workerEffort.inherit") })}</p>
      <p>{t("workerEffort.configured", { effort: current.configured || t("workerEffort.inherit") })}</p>
      <label className="settings-row"><span className="settings-label">{t("workerEffort.effort")}</span><select data-worker-effort="input" value={effort} disabled={busy} onChange={e => { setEffort(e.target.value); setResult(null); }}>
        <option value="">{t("workerEffort.inherit")}</option>
        {efforts.map(e => <option key={e} value={e}>{t(`workerEffort.${e}`)}</option>)}
      </select></label>
      <button type="submit" data-worker-effort="save" disabled={busy}>{t("workerEffort.save")}</button>
    </form>}
    {result && <p role="status" data-worker-effort-result={result}>{t(result === "saved" ? "workerEffort.saved" : "workerEffort.error", { effort: current?.effective || t("workerEffort.inherit") })}</p>}
  </div>;
}
