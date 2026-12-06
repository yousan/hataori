import { states, type State, type ThreadInfo } from "./api";

export type StateFilter = State | "attention";
export const filterStates: readonly StateFilter[] = ["attention", ...states];

export function needsAttention(x: ThreadInfo, attention: ReadonlyMap<number, unknown>): boolean {
  return attention.has(x.id) || x.state === "waiting" || x.state === "failed";
}

export function matchesState(x: ThreadInfo, selected: readonly StateFilter[], attention: ReadonlyMap<number, unknown>): boolean {
  return selected.length === 0 || selected.includes(x.state) || (selected.includes("attention") && needsAttention(x, attention));
}

// Counts always describe the permitted input, independent of every filter.
export function stateCounts(threads: readonly ThreadInfo[] | null, attention: ReadonlyMap<number, unknown>): ReadonlyMap<StateFilter, number> {
  const counts = new Map<StateFilter, number>();
  for (const x of threads ?? []) {
    counts.set(x.state, (counts.get(x.state) ?? 0) + 1);
    if (needsAttention(x, attention)) counts.set("attention", (counts.get("attention") ?? 0) + 1);
  }
  return counts;
}
