import { useEffect, useMemo, useState } from "react";
import type { ChatLayout, Me, ScopeInfo, ThreadInfo } from "./api";
import { allChannels, channelOptions, channelPreferenceKey, readChannelPreference, reconcileChannels, selectedChannels, writeChannelPreference, type ChannelPreference } from "./channelFilter";

function storage(): Storage | null {
  try { return localStorage; } catch { return null; }
}

function restore(key: string | null, identity: string | null) {
  const s = storage();
  let memoryOnly = !key || !s;
  const preference = readChannelPreference(s && { getItem: (k) => {
    try { return s.getItem(k); } catch (error) { memoryOnly = true; throw error; }
  } }, key);
  return { key, identity, preference, query: "", memoryOnly };
}

// This hook never feeds the data loader or any action. It shares only the
// selected presentation between the tree and the phone list.
export function useChannelFilter(me: Me | null, layout: ChatLayout[] | null, scopes: ScopeInfo[] | null, threads: ThreadInfo[] | null) {
  const identity = me?.person ? JSON.stringify([me.way, me.person]) : null;
  const [context, setContext] = useState<{ identity: string | null; key: string | null }>({ identity: null, key: null });
  useEffect(() => {
    let closed = false;
    void channelPreferenceKey(me).then((key) => { if (!closed) setContext({ identity, key }); });
    return () => { closed = true; };
  }, [identity]);
  // Never reuse an old person's key while the new namespace is being derived.
  const key = context.identity === identity ? context.key : null;
  const [saved, setSaved] = useState(() => restore(key, identity));
  // Switch identity before committing a render. An effect-only reset could
  // briefly show/write the preceding person's preferences under the new key.
  let current = saved;
  if (saved.key !== key || saved.identity !== identity) {
    current = restore(key, identity);
    setSaved(current);
  }
  const options = useMemo(() => channelOptions(layout, scopes, threads), [layout, scopes, threads]);
  const ready = layout !== null && scopes !== null && threads !== null;
  const preference = useMemo(() => ready ? reconcileChannels(current.preference, options, layout) : current.preference, [ready, current.preference, options, layout]);
  const selected = selectedChannels(preference, options);
  // Prune stale channels only for clients included in this permitted read.
  useEffect(() => {
    if (!ready || saved.key !== key || saved.identity !== identity || JSON.stringify(saved.preference) === JSON.stringify(preference)) return;
    const kept = writeChannelPreference(storage(), key, preference);
    setSaved((s) => s.key === key && s.identity === identity ? { ...s, preference, memoryOnly: !kept } : s);
  }, [ready, saved, key, identity, preference]);

  const change = (p: ChannelPreference) => {
    const next = ready ? reconcileChannels(p, options, layout) : p;
    const kept = writeChannelPreference(storage(), key, next);
    setSaved({ key, identity, preference: next, query: current.query, memoryOnly: !kept });
  };
  const reset = () => {
    const kept = writeChannelPreference(storage(), key, null);
    setSaved({ key, identity, preference: allChannels(), query: "", memoryOnly: !kept });
  };
  return { options, ready, preference, selected, query: current.query, memoryOnly: current.memoryOnly,
    onQuery: (query: string) => setSaved((s) => ({ ...s, query })), onChange: change, onReset: reset };
}

export type ChannelFilterControl = ReturnType<typeof useChannelFilter>;
