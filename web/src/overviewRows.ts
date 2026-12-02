import type { State, ThreadInfo } from "./api";

export type OverviewState = State | "attention" | "any";
export function overviewRows(base: readonly ThreadInfo[], state: OverviewState, attention: ReadonlyMap<number, unknown>) {
  const matches = (x: ThreadInfo, choice: OverviewState) => choice === "any" || (choice === "attention" ? attention.has(x.id) || x.state === "waiting" || x.state === "failed" : x.state === choice);
  const rows = base.filter(x => matches(x, state));
  const count = (choice: OverviewState) => base.filter(x => matches(x, choice)).length;
  // Stable order within a scope; latest recorded updates first. No event/tool
  // names are used to infer state, tasks, results or next actions.
  rows.sort((a, b) => {
    const delta = Date.parse(b.updated) - Date.parse(a.updated);
    return Number.isFinite(delta) && delta !== 0 ? delta : a.id - b.id;
  });
  return { rows, total: base.length, count };
}
