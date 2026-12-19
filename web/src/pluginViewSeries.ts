import type { PluginPoint } from "./pluginViews";

// Separate paths at every missing timestamp. Null and non-ok values are gaps,
// including a real gap between two otherwise valid returned observations.
export function pluginSegments(points: readonly PluginPoint[], step: number): PluginPoint[][] {
  const segments: PluginPoint[][] = [];
  let current: PluginPoint[] = [];
  for (const point of points) {
    if (point.status !== "ok" || point.value === null || !Number.isFinite(point.value)) { current = []; continue; }
    if (!current.length || point.at - current[current.length - 1]!.at !== step) { current = []; segments.push(current); }
    current.push(point);
  }
  return segments;
}
