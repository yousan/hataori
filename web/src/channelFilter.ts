// Browser preferences for presentation only. Inputs are already permitted by
// the server; neither these keys nor the selected set confer any authority.
import type { ChatLayout, Me, ScopeInfo, ThreadInfo } from "./api";
import type { ChatTree } from "./chatTree";

export interface ChannelOption {
  key: string;
  name: string;
  scope?: string;
}

export type ChannelPreset = "all" | "served" | "favorites" | "custom";
export interface ChannelPreference {
  preset: ChannelPreset;
  selected: string[];
  favorites: string[];
}

export function allChannels(): ChannelPreference {
  return { preset: "all", selected: [], favorites: [] };
}

export function channelOptions(layout: readonly ChatLayout[] | null, scopes: readonly ScopeInfo[] | null, threads: readonly ThreadInfo[] | null): ChannelOption[] {
  const options = new Map<string, ChannelOption>();
  for (const l of layout ?? []) for (const g of l.groups) for (const c of g.channels) {
    const key = c.scope ? `scope:${c.scope}` : `chan:${l.client}/${c.id}`;
    if (!options.has(key)) options.set(key, { key, name: scopes?.find((s) => s.key === c.scope)?.name || c.name || c.scope || c.id, scope: c.scope });
  }
  for (const s of scopes ?? []) {
    const key = `scope:${s.key}`;
    if (!options.has(key)) options.set(key, { key, name: s.name || s.key, scope: s.key });
  }
  for (const x of threads ?? []) {
    const key = `scope:${x.scope}`;
    if (!options.has(key)) options.set(key, { key, name: x.scope, scope: x.scope });
  }
  return [...options.values()];
}

export function searchChannels(options: readonly ChannelOption[], query: string): ChannelOption[] {
  const q = query.trim().toLocaleLowerCase();
  return options.filter((c) => c.name.toLocaleLowerCase().includes(q));
}

export function reconcileChannels(p: ChannelPreference, options: readonly ChannelOption[], layout: readonly ChatLayout[]): ChannelPreference {
  const known = new Set(options.map((c) => c.key));
  const recorded = new Set(layout.map((l) => l.client));
  // A missing client may not have recorded its layout after reconnecting yet.
  // Keep its preferences in storage; selectedChannels still uses only options
  // from the current permitted read. Scope keys retain the stale-key rule.
  const keep = (key: string) => {
    if (known.has(key)) return true;
    const channel = /^chan:([^/]+)\/(.+)$/.exec(key);
    return channel !== null && !recorded.has(channel[1]);
  };
  return { preset: p.preset, selected: [...new Set(p.selected)].filter(keep), favorites: [...new Set(p.favorites)].filter(keep) };
}

export function selectedChannels(p: ChannelPreference, options: readonly ChannelOption[]): ReadonlySet<string> {
  const selected = new Set(p.selected);
  const favorites = new Set(p.favorites);
  return new Set(options.filter((c) => p.preset === "all" || (p.preset === "served" ? !!c.scope : p.preset === "favorites" ? favorites.has(c.key) : selected.has(c.key))).map((c) => c.key));
}

export function toggleChannel(p: ChannelPreference, options: readonly ChannelOption[], key: string): ChannelPreference {
  const selected = new Set(selectedChannels(p, options));
  if (selected.has(key)) selected.delete(key);
  else if (options.some((c) => c.key === key)) selected.add(key);
  // A custom set can include an unrecorded client's invisible channels. Keep
  // those keys until reconciliation has that client's layout to prune them.
  const known = new Set(options.map((c) => c.key));
  const retained = p.preset === "custom" ? p.selected.filter((k) => !known.has(k)) : [];
  return { ...p, preset: "custom", selected: [...new Set([...retained, ...selected])] };
}

export function toggleFavorite(p: ChannelPreference, key: string): ChannelPreference {
  return { ...p, favorites: p.favorites.includes(key) ? p.favorites.filter((k) => k !== key) : [...p.favorites, key] };
}

// Keep the original scopes set: filtering it would reintroduce hidden layout
// channels through the tree's fallback-scope nodes. Rows and archive order stay
// untouched, as do the caller's threads, attention map and open tabs.
export function channelTree(tree: ChatTree | null, selected: ReadonlySet<string> | undefined): ChatTree | null {
  if (!tree || !selected) return tree;
  return { ...tree, groups: tree.groups.map((g) => ({ ...g, channels: g.channels.filter((c) => selected.has(c.key)) })).filter((g) => g.channels.length > 0) };
}

// Match the current list's attention fallback even when request details could
// not be read. The original list continues to classify all admitted rows.
export function channelList(threads: ThreadInfo[] | null, selected: ReadonlySet<string>, attention: ReadonlyMap<number, unknown>): ThreadInfo[] | null {
  return threads?.filter((x) => selected.has(`scope:${x.scope}`) || attention.has(x.id) || x.state === "waiting" || x.state === "failed") ?? null;
}

// A digest is a preference namespace, never an authentication proof. Do not
// leave readable person names in storage keys. If browser hashing is unavailable,
// the caller keeps choices in memory rather than using a shared fallback key.
export async function channelPreferenceKey(me: Pick<Me, "person" | "way"> | null): Promise<string | null> {
  if (!me?.person) return null;
  try {
    const bytes = new TextEncoder().encode(JSON.stringify([me.way, me.person]));
    const digest = await crypto.subtle.digest("SHA-256", bytes);
    return `hataori.channels.v1:${Array.from(new Uint8Array(digest), (n) => n.toString(16).padStart(2, "0")).join("")}`;
  } catch { return null; }
}

type PreferenceStorage = Pick<Storage, "getItem" | "setItem" | "removeItem">;

export function readChannelPreference(storage: Pick<Storage, "getItem"> | null, key: string | null): ChannelPreference {
  if (!storage || !key) return allChannels();
  try {
    const p: unknown = JSON.parse(storage.getItem(key) ?? "null");
    if (p && typeof p === "object" && "preset" in p && "selected" in p && "favorites" in p &&
        ["all", "served", "favorites", "custom"].includes(p.preset as string) &&
        Array.isArray(p.selected) && p.selected.every((k) => typeof k === "string") &&
        Array.isArray(p.favorites) && p.favorites.every((k) => typeof k === "string")) {
      return { preset: p.preset as ChannelPreset, selected: p.selected, favorites: p.favorites };
    }
  } catch { /* Storage is optional; malformed preferences confer nothing. */ }
  return allChannels();
}

export function writeChannelPreference(storage: PreferenceStorage | null, key: string | null, p: ChannelPreference | null): boolean {
  if (!storage || !key) return false;
  try {
    if (p) storage.setItem(key, JSON.stringify({ preset: p.preset, selected: p.selected, favorites: p.favorites }));
    else storage.removeItem(key);
    return true;
  } catch { return false; }
}
