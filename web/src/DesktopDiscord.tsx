import { useEffect, useRef, useState, type FormEvent } from "react";
import { t } from "./catalog";
import { discordRequest, DiscordViewRead, type DiscordState } from "./desktop-discord";

// Mounted only by an explicit Settings action. No discovery or local request
// triggers this component, network connection, prompt or credential collection.
export function DesktopDiscord({ close }: { close: () => void }) {
  const [state, setState] = useState<DiscordState>({ status: "idle" });
  const [token, setToken] = useState("");
  const [channel, setChannel] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const latest = useRef(state);
  const initial = useRef(new DiscordViewRead());
  const change = (next: DiscordState) => { latest.current = next; setState(next); };
  useEffect(() => {
    let disposed = false;
    initial.current.load(() => discordRequest({ action: "status" }), next => { if (!disposed) change(next); }).catch(() => { if (!disposed) setFailed(true); });
    return () => { disposed = true; void discordRequest({ action: "cancel", nonce: latest.current.nonce ?? "" }).catch(() => {}); };
  }, []);
  useEffect(() => {
    if (!["pending", "opening"].includes(state.status)) return;
    let disposed = false;
    const poll = window.setInterval(() => {
      discordRequest({ action: "status" }).then(next => { if (!disposed) change(next); }, () => { if (!disposed) { change({ status: "refused" }); setFailed(true); } });
    }, 1000);
    return () => { disposed = true; clearInterval(poll); };
  }, [state.status]);
  const begin = async (event: FormEvent) => {
    event.preventDefault(); if (busy) return;
    initial.current.invalidate();
    setBusy(true); setFailed(false);
    try { change(await discordRequest({ action: "begin", token, channel })); }
    catch { setFailed(true); }
    finally { setToken(""); setBusy(false); }
  };
  const cancel = async () => {
    initial.current.invalidate();
    setBusy(true);
    try { await discordRequest({ action: "cancel", nonce: latest.current.nonce ?? "" }); close(); }
    catch { setFailed(true); }
    finally { setBusy(false); }
  };
  const confirm = async () => {
    if (busy || !state.nonce || state.status !== "verified") return;
    setBusy(true);
    try { change(await discordRequest({ action: "confirm", nonce: state.nonce })); }
    catch { setFailed(true); }
    finally { setBusy(false); }
  };
  return <section>
    <h2>{t("desktop.setup.connectDiscord")}</h2>
    <p>{t("desktop.setup.discordSetup")}</p>
    <p>{t("desktop.setup.discordPermissions")}</p>
    {state.status === "idle" && <form onSubmit={begin}>
      <p><label>{t("desktop.setup.discordToken")}<input type="password" autoComplete="off" maxLength={4096} value={token} onChange={event => setToken(event.target.value)} disabled={busy} /></label></p>
      <p><label>{t("desktop.setup.discordChannel")}<input inputMode="numeric" maxLength={20} value={channel} onChange={event => setChannel(event.target.value)} disabled={busy} /></label></p>
      <button disabled={busy || !token || !channel}>{t("desktop.setup.discordVerify")}</button>
    </form>}
    {state.status === "pending" && <p>{t("desktop.setup.discordChallenge")} <code>{state.challenge}</code></p>}
    {state.account && <p>{t("desktop.setup.discordAccount", { name: state.account.name, id: state.account.id })}</p>}
    {state.status === "verified" && <button disabled={busy} onClick={confirm}>{t("desktop.setup.discordConfirm")}</button>}
    {state.status === "saved" && <p>{t("desktop.setup.discordSaved")}</p>}
    {(failed || state.status === "refused") && <p role="alert">{t("desktop.setup.discordFailed")}</p>}
    <button type="button" onClick={cancel}>{t("desktop.setup.discordCancel")}</button>
  </section>;
}
