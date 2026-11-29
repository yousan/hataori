import { useEffect, useMemo, useState } from "react";
import type { ChatLayout, Me, ScopeInfo, ThreadInfo } from "./api";
import { allChannels, channelOptions, channelPreferenceKey, readChannelPreference, reconcileChannels, selectedChannels, writeChannelPreference, type ChannelPreference } from "./channelFilter";

function storage(): Storage | null {
  try { return localStorage; } catch { return null; }
}

function restore(key: string | null) {
  const s = storage();
  let memoryOnly = !key || !s;
  const preference = readChannelPreference(s && { getItem: (k) => {
    try { return s.getItem(k); } catch (error) { memoryOnly = true; throw error; }
  } }, key);
  return { key, preference, query: "", memoryOnly };
}

// This hook never feeds the data loader or any action. It shares only the
// selected presentation between the tree and the phone list.
export function useChannelFilter(me: Me | null, layout: ChatLayout[] | null, scopes: ScopeInfo[] | null, threads: ThreadInfo[] | null) {
  const key = channelPreferenceKey(me);
  const [saved, setSaved] = useState(() => restore(key));
  // Switch identity before committing a render. An effect-only reset could
  // briefly show/write the preceding person's preferences under the new key.
  let current = saved;
  if (saved.key !== key) {
    current = restore(key);
    setSaved(current);
  }
  const options = useMemo(() => channelOptions(layout, scopes, threads), [layout, scopes, threads]);
  const ready = layout !== null && scopes !== null && threads !== null;
  const preference = useMemo(() => ready ? reconcileChannels(current.preference, options) : current.preference, [ready, current.preference, options]);
  const selected = selectedChannels(preference, options);
  // Remove revoked/stale keys only after a complete permitted layout read.
  useEffect(() => {
    if (!ready || saved.key !== key || JSON.stringify(saved.preference) === JSON.stringify(preference)) return;
    const kept = writeChannelPreference(storage(), key, preference);
    setSaved((s) => s.key === key ? { ...s, preference, memoryOnly: !kept } : s);
  }, [ready, saved, key, preference]);

  const change = (p: ChannelPreference) => {
    const next = ready ? reconcileChannels(p, options) : p;
    const kept = writeChannelPreference(storage(), key, next);
    setSaved({ key, preference: next, query: current.query, memoryOnly: !kept });
  };
  const reset = () => {
    const kept = writeChannelPreference(storage(), key, null);
    setSaved({ key, preference: allChannels(), query: "", memoryOnly: !kept });
  };
  return { options, ready, preference, selected, query: current.query, memoryOnly: current.memoryOnly,
    onQuery: (query: string) => setSaved((s) => ({ ...s, query })), onChange: change, onReset: reset };
}

export type ChannelFilterControl = ReturnType<typeof useChannelFilter>;
