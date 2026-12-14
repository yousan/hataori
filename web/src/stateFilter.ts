import { states, type State, type ThreadInfo } from "./api";
import { unavailable, unavailableStates, visibleState } from "./machine";

// A thread on an unavailable machine, or still waiting for placement, is
// counted and filtered by that, never by its last-known state.
export type StateFilter = State | "attention" | (typeof unavailableStates)[number];
export const filterStates: readonly StateFilter[] = ["attention", ...states, ...unavailableStates];

export function needsAttention(x: ThreadInfo, attention: ReadonlyMap<number, unknown>): boolean {
  // Availability comes first: a thread on an unavailable machine or waiting
  // for placement shows that, not a request read from its last-known state.
  if (unavailable(x) || x.placement_pending) return false;
  return attention.has(x.id) || x.state === "waiting" || x.state === "failed";
}

export function matchesState(x: ThreadInfo, selected: readonly StateFilter[], attention: ReadonlyMap<number, unknown>): boolean {
  return selected.length === 0 || selected.includes(visibleState(x) as StateFilter) || (selected.includes("attention") && needsAttention(x, attention));
}

// Counts always describe the permitted input, independent of every filter.
export function stateCounts(threads: readonly ThreadInfo[] | null, attention: ReadonlyMap<number, unknown>): ReadonlyMap<StateFilter, number> {
  const counts = new Map<StateFilter, number>();
  for (const x of threads ?? []) {
    const s = visibleState(x) as StateFilter;
    counts.set(s, (counts.get(s) ?? 0) + 1);
    if (needsAttention(x, attention)) counts.set("attention", (counts.get("attention") ?? 0) + 1);
  }
  return counts;
}
