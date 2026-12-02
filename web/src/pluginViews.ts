import { authorized } from "./session";

export interface PluginTitle { en: string; ja: string }
export interface PluginView { plugin: string; id: string; title: PluginTitle; audience: "owner"; metrics?: { id: string; title: PluginTitle }[] }
export interface PluginQuery { metric: string; from: number; to: number; step: number; host?: string }
export interface PluginPoint { at: number; value: number | null; status: "ok" | "missing" | "unsupported" | "unavailable"; reason?: string }
export interface PluginData { metric: string; unit: string; series: { host: string; points: PluginPoint[] }[]; status: "ok" | "partial" | "unavailable" | "unsupported"; reason?: string }

export class PluginRefused extends Error {}

async function read<T>(path: string, signal: AbortSignal): Promise<T> {
  const response = await fetch(path, authorized({ signal }));
  if (response.status === 401 || response.status === 403 || response.status === 404) throw new PluginRefused();
  if (!response.ok) throw new Error();
  return await response.json() as T;
}

export function pluginViews(signal: AbortSignal): Promise<PluginView[]> {
  return read<PluginView[]>("/api/pluginviews", signal);
}

export function pluginData(view: PluginView, query: PluginQuery, signal: AbortSignal): Promise<PluginData> {
  const params = new URLSearchParams({ plugin: view.plugin, view: view.id, metric: query.metric, from: String(query.from), to: String(query.to), step: String(query.step) });
  if (query.host) params.set("host", query.host);
  return read<PluginData>(`/api/pluginview?${params}`, signal);
}

export function pluginViewKey(view: PluginView): `plugin:${string}` {
  return `plugin:${view.plugin}:${view.id}`;
}

