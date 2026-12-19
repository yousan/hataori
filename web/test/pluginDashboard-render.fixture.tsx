import { renderToStaticMarkup } from "react-dom/server";
import { PluginChart } from "../src/PluginDashboard";

// chart renders one series with one observation at 2026-12-07T06:04:05Z.
export function chart(): string {
  const at = Date.UTC(2026, 11, 7, 6, 4, 5) / 1000;
  return renderToStaticMarkup(<PluginChart host="host-a" unit="u" points={[{ at, value: 12345.5, status: "ok" }]} query={{ metric: "m", from: at - 3600, to: at, step: 60 }} />);
}
