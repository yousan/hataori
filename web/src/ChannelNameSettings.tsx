import { useState } from "react";
import { act } from "./act";
import { t } from "./catalog";
import { authorized } from "./session";
import type { ScopeInfo } from "./api";

const path = "/api/settings/channel-name";
type Setting = { scope: string; name: string; configured: string; version: string };
async function read(scope: string): Promise<Setting> {
  const r = await fetch(`${path}?${new URLSearchParams({ scope })}`, authorized());
  if (!r.ok) throw Error();
  const value: Setting = await r.json();
  if (value.scope !== scope || typeof value.name !== "string" || typeof value.configured !== "string" || !value.version) throw Error();
  return value;
}

// Loading a category does not edit anything. A form appears only after the
// server has authorized and returned this exact channel's current setting.
export function ChannelNameSettings({ scopes }: { scopes: ScopeInfo[] }) {
  const [selected, setSelected] = useState("");
  return <section data-channel-name-settings>
    <h2>{t("channelName.title")}</h2><p>{t("channelName.explain")}</p>
    <label className="settings-row"><span className="settings-label">{t("channelName.channel")}</span><select value={selected} onChange={e => setSelected(e.target.value)}>
      <option value="">{t("channelName.choose")}</option>
      {scopes.map(s => <option key={s.key} value={s.key}>{s.name || s.key}</option>)}
    </select></label>
    {selected && scopes.some(s => s.key === selected) && <ChannelNameEditor key={selected} scope={selected} />}
  </section>;
}

function ChannelNameEditor({ scope }: { scope: string }) {
  const [current, setCurrent] = useState<Setting | null>(null);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<"saved" | "invalid" | "error" | null>(null);
  const load = async () => {
    setBusy(true); setResult(null); setCurrent(null);
    try { const value = await read(scope); setCurrent(value); setName(value.name); }
    catch { setResult("error"); }
    finally { setBusy(false); }
  };
  const save = async () => {
    if (!current || busy) return;
    setBusy(true); setResult(null);
    // The server refuses surrounding spaces, so send what it would keep and
    // check the read-back against that.
    const wanted = name.trim();
    try {
      const out = await act(path, { scope, version: current.version, name: wanted });
      // A name the server refuses as invalid changed nothing: keep the form
      // and the typed text so the person can correct it.
      if (!out.ok && out.status === 400) { setResult("invalid"); return; }
      if (!out.ok) throw Error();
      const actual = await read(scope);
      if (actual.name !== wanted) throw Error();
      setCurrent(actual); setName(actual.name); setResult("saved");
    } catch { setCurrent(null); setResult("error"); }
    finally { setBusy(false); }
  };
  return <div>
    <button type="button" disabled={busy} data-channel-name="read" onClick={() => void load()}>{t("channelName.read")}</button>
    {current && <form onSubmit={e => { e.preventDefault(); void save(); }}>
      <p>{t("channelName.configured", { name: current.configured || t("channelName.fallback") })}</p>
      <label className="settings-row"><span className="settings-label">{t("channelName.name")}</span><input data-channel-name="input" value={name} disabled={busy} onChange={e => { setName(e.target.value); setResult(null); }} /></label>
      <p>{t("channelName.clear")}</p>
      <button type="submit" data-channel-name="save" disabled={busy}>{t("channelName.save")}</button>
    </form>}
    {result && <p role="status" data-channel-name-result={result}>{t(result === "saved" ? "channelName.saved" : result === "invalid" ? "channelName.invalid" : "channelName.error", { name: current?.name || t("channelName.fallback") })}</p>}
  </div>;
}
