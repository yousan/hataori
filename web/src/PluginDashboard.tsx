import { useEffect, useRef, useState } from "react";
import { lang, t } from "./catalog";
import { watchProof } from "./session";
import { PluginViewLease } from "./pluginViewLease";
import { pollPluginViews } from "./pluginViewDiscovery";
import { pluginData, pluginViews, PluginRefused, type PluginData, type PluginQuery, type PluginView } from "./pluginViews";
import { pluginSegments } from "./pluginViewSeries";
import "./pluginDashboard.css";

// Discovery contains only currently granted owner metadata. It is never stored.
export function usePluginViews(signedOut: boolean) {
  const [views, setViews] = useState<PluginView[]>([]);
  const [revision, setRevision] = useState(0);
  const activeLease = useRef<PluginViewLease<PluginView[]> | null>(null);
  useEffect(() => watchProof(() => { activeLease.current?.clear(); setViews([]); setRevision((n) => n + 1); }), []);
  useEffect(() => {
    const lease = new PluginViewLease<PluginView[]>((value) => setViews(value ?? []));
    activeLease.current = lease;
    setViews([]);
    const stop = signedOut ? () => lease.clear() : pollPluginViews(lease, pluginViews, (error) => error instanceof PluginRefused);
    return () => { stop(); if (activeLease.current === lease) activeLease.current = null; };
  }, [signedOut, revision]);
  return { views: signedOut ? [] : views, revision, clear: () => { setViews([]); setRevision((n) => n + 1); } };
}

export function PluginDashboard(props: { view: PluginView; active: boolean; revision: number; onRefused: () => void }) {
  const [metric, setMetric] = useState(props.view.metrics?.[0]?.id ?? "");
  const [range, setRange] = useState(3600);
  const [host, setHost] = useState("");
  const [data, setData] = useState<PluginData | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [query, setQuery] = useState<PluginQuery | null>(null);
  // Refusal callback identity may change on clock renders; it must not restart
  // a request/lease. Revision changes synchronously clear old session data.
  const [refusal] = useState(() => ({ current: props.onRefused }));
  refusal.current = props.onRefused;
  useEffect(() => {
    const lease = new PluginViewLease<{ data: PluginData; query: PluginQuery }>((value, failed) => { setData(value?.data ?? null); setQuery(value?.query ?? null); setUnavailable(failed); });
    setData(null); setUnavailable(false);
    if (!props.active) return;
    const poll = () => {
      const step = range > 86400 ? 600 : range > 3600 ? 120 : 60;
      const to = Math.floor(Date.now() / 1000 / step) * step;
      const q = { metric, from: to - range, to, step, host };
      void lease.load(async (signal) => ({ data: await pluginData(props.view, q, signal), query: q }), (error) => {
        if (!(error instanceof PluginRefused)) return false;
        refusal.current();
        return true;
      });
    };
    poll();
    const timer = setInterval(poll, 5000);
    return () => { clearInterval(timer); lease.clear(); };
  }, [props.active, props.revision, props.view.plugin, props.view.id, metric, range, host, refusal]);
  return <div className="plugin-dashboard" data-plugin-state={unavailable ? "unavailable" : data ? "ready" : "loading"}>
    <h1>{props.view.title[lang]}</h1>
    <div className="plugin-controls">
      {!!props.view.metrics?.length && <label>{t("plugin.metric")} <select value={metric} onChange={(event) => setMetric(event.target.value)}>{props.view.metrics.map((item) => <option key={item.id} value={item.id}>{item.title[lang]}</option>)}</select></label>}
      <label>{t("plugin.range")} <select value={range} onChange={(event) => setRange(Number(event.target.value))}>
        <option value={3600}>{t("plugin.hour")}</option><option value={86400}>{t("plugin.day")}</option><option value={604800}>{t("plugin.week")}</option>
      </select></label>
      <label>{t("plugin.host")} <select value={host} onChange={(event) => setHost(event.target.value)}><option value="">{t("plugin.allHosts")}</option>{[...new Set([host, ...data?.series.map((series) => series.host) ?? []])].filter(Boolean).map((name) => <option key={name} value={name}>{name}</option>)}</select></label>
    </div>
    {!data ? <p role="status">{t(unavailable ? "plugin.unavailable" : "plugin.loading")}</p> : <>
      <p>{t(`plugin.${data.status}`)} {data.unit}</p>
      {!data.series.length && <p>{t("plugin.empty")}</p>}
      {data.series.map((series) => <PluginChart key={series.host} host={series.host} points={series.points} unit={data.unit} query={query!} />)}
    </>}
  </div>;
}

// PluginChart formats every time and number in the page language, not the
// browser's locale. Exported for the render test.
export function PluginChart(props: { host: string; points: PluginData["series"][number]["points"]; unit: string; query: PluginQuery }) {
  const segments = pluginSegments(props.points, props.query.step);
  const values = segments.flat().map((point) => point.value!);
  const min = Math.min(0, ...values), max = Math.max(1, ...values);
  const x = (at: number) => 40 + (at - props.query.from) / Math.max(1, props.query.to - props.query.from) * 900;
  const y = (value: number) => 160 - (value - min) / (max - min) * 140;
  return <figure className="plugin-chart">
    <figcaption>{t("plugin.seriesLabel", { host: props.host, unit: props.unit })}</figcaption>
    <svg viewBox="0 0 960 185" role="img" aria-label={t("plugin.chart", { host: props.host })}>
      <text x="0" y="20">{max.toLocaleString(lang)}</text><text x="0" y="160">{min.toLocaleString(lang)}</text>
      {segments.map((segment, index) => <g key={index}><polyline fill="none" points={segment.map((point) => `${x(point.at)},${y(point.value!)}`).join(" ")} />{segment.map((point) => <circle key={point.at} cx={x(point.at)} cy={y(point.value!)} r="2" />)}</g>)}
    </svg>
    <p className="plugin-time">{t("plugin.period", { from: time(props.query.from), to: time(props.query.to) })}</p>
    <details><summary>{t("plugin.observations")}</summary><table><thead><tr><th>{t("plugin.time")}</th><th>{t("plugin.value")}</th><th>{t("plugin.status")}</th></tr></thead><tbody>{props.points.map((point) => <tr key={point.at}><td>{time(point.at)}</td><td>{point.status === "ok" && point.value !== null ? point.value.toLocaleString(lang) : t("plugin.gap")}</td><td>{t(`plugin.${point.status}`)}</td></tr>)}</tbody></table></details>
  </figure>;
}

// time is a Unix time in seconds as the plugin view shows it, in the page language.
function time(at: number): string {
  return new Date(at * 1000).toLocaleString(lang);
}
